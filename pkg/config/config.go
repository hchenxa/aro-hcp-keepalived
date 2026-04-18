package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	// Azure settings
	SubscriptionID string
	ResourceGroup  string
	ClusterName    string

	// Slack settings
	SlackWebhookURL string

	// Monitor settings
	// Interval when cluster is healthy
	HealthyInterval time.Duration
	// Interval when cluster is not found
	UnhealthyInterval time.Duration
	// Interval when cluster is in a transitional state (Creating, Upgrading, Deleting)
	ProvisioningInterval time.Duration

	// Number of consecutive NotFound checks before confirming cluster is truly gone
	NotFoundThreshold int

	// Deploy settings
	DeployScript string

	// Run mode
	// When true, exit after one successful check or after redeploy completes
	RunOnce bool

	// Cluster creation settings
	GitRepoURL string
	DeployUser string
	GoBinaryPath string
}

func LoadFromEnv() (*Config, error) {
	cfg := &Config{
		SubscriptionID:  os.Getenv("AZURE_SUBSCRIPTION_ID"),
		ResourceGroup:   os.Getenv("AZURE_RESOURCE_GROUP"),
		ClusterName:     os.Getenv("AKS_CLUSTER_NAME"),
		SlackWebhookURL: os.Getenv("SLACK_WEBHOOK_URL"),
		DeployScript:    os.Getenv("DEPLOY_SCRIPT"),
		GitRepoURL:      getEnvDefault("GIT_REPO_URL", "git@github.com:Azure/ARO-HCP.git"),
		DeployUser:      getEnvDefault("DEPLOY_USER", "oasis"),
		GoBinaryPath:    getEnvDefault("GO_BINARY_PATH", "/opt/homebrew/bin/go"),
		RunOnce:         os.Getenv("RUN_ONCE") == "true",
	}

	if cfg.SubscriptionID == "" {
		return nil, fmt.Errorf("AZURE_SUBSCRIPTION_ID is required")
	}
	if cfg.ResourceGroup == "" {
		return nil, fmt.Errorf("AZURE_RESOURCE_GROUP is required")
	}
	if cfg.ClusterName == "" {
		return nil, fmt.Errorf("AKS_CLUSTER_NAME is required")
	}

	var err error
	cfg.HealthyInterval, err = parseDurationEnv("HEALTHY_INTERVAL", 1*time.Hour)
	if err != nil {
		return nil, err
	}
	cfg.UnhealthyInterval, err = parseDurationEnv("UNHEALTHY_INTERVAL", 5*time.Minute)
	if err != nil {
		return nil, err
	}
	cfg.ProvisioningInterval, err = parseDurationEnv("PROVISIONING_INTERVAL", 5*time.Minute)
	if err != nil {
		return nil, err
	}

	cfg.NotFoundThreshold, err = parseIntEnv("NOT_FOUND_THRESHOLD", 5)
	if err != nil {
		return nil, err
	}

	return cfg, nil
}

func getEnvDefault(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func parseIntEnv(envKey string, defaultVal int) (int, error) {
	val := os.Getenv(envKey)
	if val == "" {
		return defaultVal, nil
	}
	n, err := strconv.Atoi(val)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %w", envKey, err)
	}
	if n < 1 {
		return 0, fmt.Errorf("invalid %s: must be >= 1", envKey)
	}
	return n, nil
}

// parseDurationEnv parses a duration from an environment variable.
// Supports Go duration strings like "1h", "5m", "30s", "6h".
func parseDurationEnv(envKey string, defaultVal time.Duration) (time.Duration, error) {
	val := os.Getenv(envKey)
	if val == "" {
		return defaultVal, nil
	}
	d, err := time.ParseDuration(val)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %w (examples: 5m, 1h, 6h)", envKey, err)
	}
	return d, nil
}
