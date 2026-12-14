package aws

import (
	"context"
	"testing"

	"github.com/go-logr/logr"

	modelAWS "github.com/external-secrets/reloader/pkg/models/aws"
)

// TestCreateAWSSDKConfig_Default verifies that the "default" auth method resolves
// credentials through the SDK default chain and needs no Kubernetes client.
func TestCreateAWSSDKConfig_Default(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDEXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("AWS_SESSION_TOKEN", "token")
	t.Setenv("AWS_CONFIG_FILE", "/dev/null")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")

	cfg, err := CreateAWSSDKConfig(context.Background(), nil, modelAWS.AWSSDKAuth{
		AuthMethod: AuthMethodDefault,
		Region:     "eu-west-1",
	}, logr.Discard())
	if err != nil {
		t.Fatalf("CreateAWSSDKConfig: %v", err)
	}
	if cfg.Region != "eu-west-1" {
		t.Errorf("Region = %q, want eu-west-1", cfg.Region)
	}
	creds, err := cfg.Credentials.Retrieve(context.Background())
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if creds.AccessKeyID != "AKIDEXAMPLE" || creds.SessionToken != "token" {
		t.Errorf("unexpected credentials from default chain: %q / %q", creds.AccessKeyID, creds.SessionToken)
	}
}

func TestCreateAWSSDKConfig_Unsupported(t *testing.T) {
	_, err := CreateAWSSDKConfig(context.Background(), nil, modelAWS.AWSSDKAuth{AuthMethod: "nope"}, logr.Discard())
	if err == nil {
		t.Fatal("expected error for unsupported auth method")
	}
}
