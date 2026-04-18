# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

aro-hcp-keepalived is a Go service that monitors an Azure AKS cluster and automatically redeploys it if the cluster disappears. It polls the AKS cluster's provisioning state via the Azure SDK, and when the cluster is confirmed missing (after a configurable threshold of consecutive NotFound checks), it clones the ARO-HCP repo and runs `make personal-dev-env` to recreate it. Failed deployments trigger automatic cleanup via `make cleanup-entrypoint/Region`. Slack notifications are sent for state transitions.

## Build & Run

```bash
make build        # builds ./aro-hcp-keepalived binary
make run          # builds and runs
make test         # go test ./...
make docker-build # builds container image
make tidy         # go mod tidy
make clean        # removes binary
```

## Required Environment Variables

- `AZURE_SUBSCRIPTION_ID` - Azure subscription ID (required)
- `AZURE_RESOURCE_GROUP` - Azure resource group containing the AKS cluster (required)
- `AKS_CLUSTER_NAME` - Name of the AKS cluster to monitor (required)
- `SLACK_WEBHOOK_URL` - Slack incoming webhook URL (optional)
- `GIT_REPO_URL` - ARO-HCP git repo to clone for deploy (default: `git@github.com:Azure/ARO-HCP.git`)
- `DEPLOY_USER` - User for personal-dev-env deploy (default: `oasis`)
- `GO_BINARY_PATH` - Path to Go binary used during deploy (default: `/opt/homebrew/bin/go`)
- `HEALTHY_INTERVAL` / `UNHEALTHY_INTERVAL` / `PROVISIONING_INTERVAL` - Go duration strings for poll intervals (defaults: 1h / 5m / 5m)
- `NOT_FOUND_THRESHOLD` - Consecutive NotFound checks before triggering redeploy (default: 5)

Azure authentication uses `azidentity.NewDefaultAzureCredential` (supports env vars, managed identity, Azure CLI, etc.).

## Architecture

- `main.go` - Event loop: polls cluster state on a timer, manages state transitions and triggers deploy/cleanup in background goroutines
- `pkg/config/` - Environment-based configuration loading
- `pkg/monitor/` - AKS cluster state checking via Azure SDK (`armcontainerservice.ManagedClustersClient`)
- `pkg/deployer/` - Clones ARO-HCP repo, runs `make personal-dev-env` for creation and `make cleanup-entrypoint/Region` for cleanup; streams command output; thread-safe deploy-in-progress tracking
- `pkg/notifier/` - Slack webhook notifications for cluster state changes and deploy events

## Key Behaviors

- Cluster states: Succeeded, NotFound, Creating, Deleting, Upgrading, Failed
- NotFound requires crossing a configurable threshold before triggering redeploy (avoids false positives)
- Only one deploy runs at a time (mutex-guarded `IsDeploying()` flag)
- Failed deploys automatically run cleanup before allowing retry
- Poll interval adapts based on cluster state (healthy=slow, unhealthy/provisioning=fast)
