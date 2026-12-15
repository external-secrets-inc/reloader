package sqs

import (
	"testing"

	"github.com/external-secrets/reloader/internal/listener/schema"
)

// Captured from a real EventBridge -> SQS delivery (account id anonymized).
const ssmParameterChangeUpdate = `{
  "version": "0",
  "id": "8c6c1d6c-0e1f-2a3b-4c5d-6e7f8a9b0c1d",
  "detail-type": "Parameter Store Change",
  "source": "aws.ssm",
  "account": "123456789012",
  "time": "2026-12-14T13:44:57Z",
  "region": "eu-west-1",
  "resources": [
    "arn:aws:ssm:eu-west-1:123456789012:parameter/reloader-test/db/password"
  ],
  "detail": {
    "name": "/reloader-test/db/password",
    "type": "SecureString",
    "operation": "Update"
  }
}`

// Same shape as docs/sources/aws-sqs.md "Default AWS SQS Message Schema".
const secretsManagerCloudTrail = `{
  "version": "0",
  "id": "79f04f06-924c-7a00-b3f8-e532167d23e0",
  "detail-type": "AWS API Call via CloudTrail",
  "source": "aws.secretsmanager",
  "account": "123456789012",
  "time": "2024-10-23T12:26:45Z",
  "region": "eu-west-1",
  "resources": [],
  "detail": {
    "eventTime": "2024-10-23T12:26:45Z",
    "eventName": "PutSecretValue",
    "requestParameters": {
      "secretId": "arn:aws:secretsmanager:eu-west-1:123456789012:secret:prod/test-secret-123456"
    }
  }
}`

func TestParseEvent(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		wantErr       bool
		wantID        string
		wantTimestamp string
	}{
		{
			name:          "parameter store change uses detail.name, and event time + id as the timestamp",
			body:          ssmParameterChangeUpdate,
			wantID:        "/reloader-test/db/password",
			wantTimestamp: "2026-12-14T13:44:57Z/8c6c1d6c-0e1f-2a3b-4c5d-6e7f8a9b0c1d",
		},
		{
			name: "parameter store event without an id falls back to the event time",
			body: `{"source":"aws.ssm","detail-type":"Parameter Store Change","time":"2026-12-14T13:44:56Z",
				"detail":{"name":"/reloader-test/db/password","type":"SecureString","operation":"Create"}}`,
			wantID:        "/reloader-test/db/password",
			wantTimestamp: "2026-12-14T13:44:56Z",
		},
		{
			name: "parameter name without leading slash is passed through as is",
			body: `{"source":"aws.ssm","detail-type":"Parameter Store Change","time":"2026-12-14T13:44:56Z",
				"detail":{"name":"flat-param","type":"String","operation":"Update"}}`,
			wantID:        "flat-param",
			wantTimestamp: "2026-12-14T13:44:56Z",
		},
		{
			name:    "parameter store change without detail.name is rejected",
			body:    `{"source":"aws.ssm","detail-type":"Parameter Store Change","time":"2026-12-14T13:44:56Z","detail":{}}`,
			wantErr: true,
		},
		{
			name:          "secrets manager cloudtrail event is unchanged",
			body:          secretsManagerCloudTrail,
			wantID:        "arn:aws:secretsmanager:eu-west-1:123456789012:secret:prod/test-secret-123456",
			wantTimestamp: "2024-10-23T12:26:45Z",
		},
		{
			name: "other aws.ssm detail-types are rejected",
			body: `{"source":"aws.ssm","detail-type":"AWS API Call via CloudTrail",
				"detail":{"eventTime":"2026-12-14T13:44:56Z","requestParameters":{"name":"/x"}}}`,
			wantErr: true,
		},
		{
			// An empty identifier would match any find.name.regexp that matches "" (e.g. ".*").
			name:    "event without a secret identifier is rejected",
			body:    `{"source":"aws.secretsmanager","detail-type":"AWS API Call via CloudTrail","detail":{"eventTime":"2026-12-14T13:44:56Z"}}`,
			wantErr: true,
		},
		{
			name:    "invalid json",
			body:    `not json`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseEvent([]byte(tt.body))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got event %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.SecretIdentifier != tt.wantID {
				t.Errorf("SecretIdentifier = %q, want %q", got.SecretIdentifier, tt.wantID)
			}
			if got.RotationTimestamp != tt.wantTimestamp {
				t.Errorf("RotationTimestamp = %q, want %q", got.RotationTimestamp, tt.wantTimestamp)
			}
			if got.TriggerSource != schema.AWS_SQS {
				t.Errorf("TriggerSource = %q, want %q", got.TriggerSource, schema.AWS_SQS)
			}
		})
	}
}

// Two changes of the same parameter inside one second must still produce different
// annotation values, otherwise the second one is a no-op and ESO does not re-sync.
func TestParseEvent_SameSecondChangesGetDifferentTimestamps(t *testing.T) {
	body := func(id string) []byte {
		return []byte(`{"id":"` + id + `","source":"aws.ssm","detail-type":"Parameter Store Change","time":"2026-12-14T13:44:57Z",
			"detail":{"name":"/reloader-test/db/password","type":"SecureString","operation":"Update"}}`)
	}
	first, err := parseEvent(body("11111111-aaaa-bbbb-cccc-000000000001"))
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := parseEvent(body("11111111-aaaa-bbbb-cccc-000000000002"))
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if first.RotationTimestamp == second.RotationTimestamp {
		t.Fatalf("same-second events got the same RotationTimestamp %q", first.RotationTimestamp)
	}
}
