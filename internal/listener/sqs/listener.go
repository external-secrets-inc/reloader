package sqs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/go-logr/logr"

	"github.com/external-secrets/reloader/internal/events"
	"github.com/external-secrets/reloader/internal/listener/schema"
	awsListener "github.com/external-secrets/reloader/pkg/listener/aws"
)

// Constants for authentication methods.
const (
	AuthMethodStatic = "static"
	AuthMethodIRSA   = "irsa"
)

// EventBridge source and detail-type of the native AWS Systems Manager
// Parameter Store change event.
// See https://docs.aws.amazon.com/systems-manager/latest/userguide/monitoring-systems-manager-event-examples.html
const (
	ssmEventSource               = "aws.ssm"
	ssmParameterChangeDetailType = "Parameter Store Change"
)

type SecretMessage struct {
	ID         string              `json:"id"`
	Source     string              `json:"source"`
	DetailType string              `json:"detail-type"`
	Time       string              `json:"time"`
	Detail     SecretMessageDetail `json:"detail"`
}

type SecretMessageDetail struct {
	// CloudTrail ("AWS API Call via CloudTrail") fields.
	EventTime         string            `json:"eventTime"`
	RequestParameters RequestParameters `json:"requestParameters"`

	// Parameter Store Change fields.
	Name      string `json:"name"`
	Operation string `json:"operation"`
}

type RequestParameters struct {
	SecretId string `json:"secretId"`
}

// AWSSQSListener handles AWS SQS notifications.
type AWSSQSListener struct {
	context   context.Context
	listener  *awsListener.AWSSQSListener
	eventChan chan events.SecretRotationEvent
	logger    logr.Logger
}

// Start begins polling the SQS queue for messages.
func (h *AWSSQSListener) Start() error {
	msgCh, errCh := h.listener.Start()
	go func() {
		for {
			select {
			case messages, ok := <-msgCh:
				if !ok {
					h.logger.Info("Message channel closed, stopping listener...")
					return
				}
				for _, message := range messages {
					if err := h.processMessage(message); err != nil {
						h.logger.Error(err, "Failed to process message")
						continue
					}
				}
			case err, ok := <-errCh:
				if !ok {
					h.logger.Info("Error channel closed, stopping listener...")
					return
				}
				h.logger.Error(err, "Error receiving SQS messages")
			}
		}
	}()
	return nil
}

// processMessage processes an SQS message and publishes the result to the eventChan.
func (h *AWSSQSListener) processMessage(message sqstypes.Message) error {
	if message.Body == nil {
		h.logger.Error(fmt.Errorf("empty body"), "Received message with empty body")
		return fmt.Errorf("received message with empty body")
	}
	h.logger.Info("Processing message", "MessageBody", *message.Body)
	// Unmarshal the message body into a events.SecretRotationEvent

	event, err := parseEvent([]byte(*message.Body))
	if err != nil {
		h.logger.Error(err, "Failed to parse message body")
		return fmt.Errorf("failed to parse message body")
	}

	// Publish the event to the eventChan
	select {
	case h.eventChan <- *event:
		h.logger.Info("Published event to eventChan", "Event", event)
		return nil
	case <-h.context.Done():
		return h.context.Err()
	}
}

// Stop stops polling the SQS queue.
func (h *AWSSQSListener) Stop() error {
	h.logger.Info("Stopping AWS SQS Listener...")
	return h.listener.Stop()
}

func parseEvent(jsonData []byte) (*events.SecretRotationEvent, error) {
	var event SecretMessage
	err := json.Unmarshal(jsonData, &event)
	if err != nil {
		return nil, err
	}

	if event.Source == ssmEventSource {
		if event.DetailType != ssmParameterChangeDetailType {
			return nil, fmt.Errorf("unsupported %s event %q", ssmEventSource, event.DetailType)
		}
		if event.Detail.Name == "" {
			return nil, errors.New("parameter store change event has no detail.name")
		}
		// The event time has one-second resolution. The event id is added so two changes
		// of the same parameter inside one second still produce a new annotation value
		// (an unchanged value would not make ESO reconcile).
		timestamp := event.Time
		if event.ID != "" {
			timestamp = event.Time + "/" + event.ID
		}
		// The parameter name is what ExternalSecrets reference in remoteRef.key
		// when they use the ParameterStore provider.
		return &events.SecretRotationEvent{
			SecretIdentifier:  event.Detail.Name,
			RotationTimestamp: timestamp,
			TriggerSource:     schema.AWS_SQS,
		}, nil
	}

	// An empty identifier would match every find.name.regexp that matches "" (e.g. ".*").
	if event.Detail.RequestParameters.SecretId == "" {
		return nil, errors.New("event has no detail.requestParameters.secretId")
	}

	secretEvent := &events.SecretRotationEvent{
		SecretIdentifier:  event.Detail.RequestParameters.SecretId,
		RotationTimestamp: event.Detail.EventTime,
		TriggerSource:     schema.AWS_SQS,
	}

	return secretEvent, nil
}
