package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/hchenxa/aro-hcp-keepalived/pkg/config"
	"github.com/hchenxa/aro-hcp-keepalived/pkg/deployer"
	"github.com/hchenxa/aro-hcp-keepalived/pkg/monitor"
	"github.com/hchenxa/aro-hcp-keepalived/pkg/notifier"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	cfg, err := config.LoadFromEnv()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	aksMonitor, err := monitor.NewAKSMonitor(cfg.SubscriptionID, cfg.ResourceGroup, cfg.ClusterName)
	if err != nil {
		log.Fatalf("Failed to create AKS monitor: %v", err)
	}

	var slack *notifier.SlackNotifier
	if cfg.SlackWebhookURL != "" {
		slack = notifier.NewSlackNotifier(cfg.SlackWebhookURL)
	}

	// Set up deployer for cluster creation
	workDir := filepath.Join(os.TempDir(), "aro-hcp-keepalived")
	if err := os.MkdirAll(workDir, 0755); err != nil {
		log.Fatalf("Failed to create work directory: %v", err)
	}
	clusterDeployer := deployer.NewDeployer(cfg.GitRepoURL, cfg.DeployUser, cfg.GoBinaryPath, workDir)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Handle graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		log.Printf("Received signal %v, shutting down...", sig)
		cancel()
	}()

	log.Printf("Starting AKS keepalive monitor for cluster %s in resource group %s", cfg.ClusterName, cfg.ResourceGroup)
	if cfg.RunOnce {
		log.Printf("Running in run-once mode")
	}
	log.Printf("Intervals - healthy: %v, unhealthy: %v, provisioning: %v", cfg.HealthyInterval, cfg.UnhealthyInterval, cfg.ProvisioningInterval)
	log.Printf("Not found threshold: %d consecutive checks", cfg.NotFoundThreshold)

	// confirmedState tracks the state after threshold confirmation
	confirmedState := monitor.ClusterState("")
	notFoundCount := 0

	if cfg.RunOnce {
		runOnce(ctx, aksMonitor, slack, cfg, clusterDeployer)
		return
	}

	timer := time.NewTimer(0) // fire immediately for first check
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("Monitor stopped.")
			return
		case <-timer.C:
			state, nextInterval := checkCluster(ctx, aksMonitor, slack, cfg, &confirmedState, &notFoundCount, clusterDeployer)
			_ = state
			log.Printf("Next check in %v", nextInterval)
			timer.Reset(nextInterval)
		}
	}
}

func runOnce(ctx context.Context, aksMonitor *monitor.AKSMonitor, slack *notifier.SlackNotifier, cfg *config.Config, clusterDeployer *deployer.Deployer) {
	// Phase 1: Check current state, confirm NotFound with threshold
	notFoundCount := 0
	for {
		if ctx.Err() != nil {
			log.Println("Context cancelled, exiting.")
			return
		}

		state, err := aksMonitor.CheckClusterState(ctx)
		if err != nil {
			log.Printf("Error checking cluster: %v", err)
			time.Sleep(cfg.UnhealthyInterval)
			continue
		}

		switch state {
		case monitor.ClusterStateSucceeded:
			log.Printf("Cluster %s is healthy, exiting.", cfg.ClusterName)
			return

		case monitor.ClusterStateNotFound:
			notFoundCount++
			log.Printf("Cluster %s is NOT found (%d/%d consecutive checks).", cfg.ClusterName, notFoundCount, cfg.NotFoundThreshold)
			if notFoundCount >= cfg.NotFoundThreshold {
				log.Printf("Cluster %s confirmed NOT found after %d consecutive checks.", cfg.ClusterName, notFoundCount)
				// Proceed to redeploy
				goto redeploy
			}
			time.Sleep(cfg.UnhealthyInterval)

		case monitor.ClusterStateCreating, monitor.ClusterStateUpgrading:
			log.Printf("Cluster %s is in %s state, waiting...", cfg.ClusterName, state)
			notFoundCount = 0
			time.Sleep(cfg.ProvisioningInterval)

		case monitor.ClusterStateFailed:
			log.Printf("Cluster %s is in Failed state, will attempt redeploy.", cfg.ClusterName)
			goto redeploy

		case monitor.ClusterStateDeleting:
			log.Printf("Cluster %s is being deleted, waiting for deletion to complete...", cfg.ClusterName)
			notFoundCount = 0
			time.Sleep(cfg.ProvisioningInterval)

		default:
			log.Printf("Cluster %s is in state: %s, waiting...", cfg.ClusterName, state)
			notFoundCount = 0
			time.Sleep(cfg.UnhealthyInterval)
		}
	}

redeploy:
	// Phase 2: Notify and trigger redeploy (retry until success)
	for {
		if ctx.Err() != nil {
			log.Println("Context cancelled, exiting.")
			return
		}

		if slack != nil {
			if err := slack.NotifyClusterDown(cfg.ClusterName, cfg.ResourceGroup); err != nil {
				log.Printf("Failed to send Slack notification: %v", err)
			}
			if err := slack.NotifyDeployStarted(cfg.ClusterName); err != nil {
				log.Printf("Failed to send Slack notification: %v", err)
			}
		}

		err := clusterDeployer.Deploy(ctx, nil)
		if err != nil {
			log.Printf("Cluster creation failed: %v", err)
			if slack != nil {
				if notifyErr := slack.NotifyDeployFailed(cfg.ClusterName, err); notifyErr != nil {
					log.Printf("Failed to send Slack notification: %v", notifyErr)
				}
			}
			log.Printf("Starting cleanup for failed deployment of %s...", cfg.ClusterName)
			if cleanupErr := clusterDeployer.Cleanup(ctx, nil); cleanupErr != nil {
				log.Printf("Cleanup failed: %v", cleanupErr)
			}
			log.Printf("Deploy failed, will retry after %v...", cfg.UnhealthyInterval)
			time.Sleep(cfg.UnhealthyInterval)
			continue
		}

		// Phase 3: Wait for cluster to reach Succeeded state
		log.Printf("Deploy completed, waiting for cluster %s to reach Succeeded state...", cfg.ClusterName)
		succeeded := false
		for {
			if ctx.Err() != nil {
				log.Println("Context cancelled, exiting.")
				return
			}

			time.Sleep(cfg.ProvisioningInterval)

			state, err := aksMonitor.CheckClusterState(ctx)
			if err != nil {
				log.Printf("Error checking cluster: %v", err)
				continue
			}

			switch state {
			case monitor.ClusterStateSucceeded:
				log.Printf("Cluster %s is now healthy.", cfg.ClusterName)
				if slack != nil {
					if err := slack.NotifyClusterRecovered(cfg.ClusterName, cfg.ResourceGroup); err != nil {
						log.Printf("Failed to send Slack notification: %v", err)
					}
				}
				succeeded = true
			case monitor.ClusterStateFailed:
				log.Printf("Cluster %s entered Failed state after deploy, will cleanup and retry.", cfg.ClusterName)
				if slack != nil {
					if err := slack.NotifyDeployFailed(cfg.ClusterName, fmt.Errorf("cluster entered Failed provisioning state")); err != nil {
						log.Printf("Failed to send Slack notification: %v", err)
					}
				}
				log.Printf("Starting cleanup for failed deployment of %s...", cfg.ClusterName)
				if cleanupErr := clusterDeployer.Cleanup(ctx, nil); cleanupErr != nil {
					log.Printf("Cleanup failed: %v", cleanupErr)
				}
			default:
				log.Printf("Cluster %s is in state: %s, waiting...", cfg.ClusterName, state)
				continue
			}
			break
		}

		if succeeded {
			return
		}
		log.Printf("Retrying deploy after %v...", cfg.UnhealthyInterval)
		time.Sleep(cfg.UnhealthyInterval)
	}
}

func checkCluster(ctx context.Context, aksMonitor *monitor.AKSMonitor, slack *notifier.SlackNotifier, cfg *config.Config, confirmedState *monitor.ClusterState, notFoundCount *int, clusterDeployer *deployer.Deployer) (monitor.ClusterState, time.Duration) {
	state, err := aksMonitor.CheckClusterState(ctx)
	if err != nil {
		log.Printf("Error checking cluster: %v", err)
		return *confirmedState, cfg.UnhealthyInterval
	}

	switch state {
	case monitor.ClusterStateSucceeded:
		log.Printf("Cluster %s is healthy.", cfg.ClusterName)
		*notFoundCount = 0
		if clusterDeployer.IsDeploying() {
			log.Printf("Cluster %s is in Succeeded state but deploy is still in progress, waiting for deploy to finish.", cfg.ClusterName)
			return state, cfg.ProvisioningInterval
		}
		if *confirmedState != monitor.ClusterStateSucceeded {
			log.Printf("Cluster %s is in Succeeded state.", cfg.ClusterName)
			if slack != nil {
				if err := slack.NotifyClusterRecovered(cfg.ClusterName, cfg.ResourceGroup); err != nil {
					log.Printf("Failed to send Slack notification: %v", err)
				}
			}
		}
		*confirmedState = monitor.ClusterStateSucceeded
		return state, cfg.HealthyInterval

	case monitor.ClusterStateNotFound:
		if clusterDeployer.IsDeploying() {
			log.Printf("Cluster %s is NOT found but deploy is in progress, waiting...", cfg.ClusterName)
			return state, cfg.ProvisioningInterval
		}
		*notFoundCount++
		log.Printf("Cluster %s is NOT found (%d/%d consecutive checks).", cfg.ClusterName, *notFoundCount, cfg.NotFoundThreshold)

		if *notFoundCount >= cfg.NotFoundThreshold {
			if *confirmedState != monitor.ClusterStateNotFound {
				log.Printf("Cluster %s confirmed NOT found after %d consecutive checks.", cfg.ClusterName, *notFoundCount)
				if slack != nil {
					if err := slack.NotifyClusterDown(cfg.ClusterName, cfg.ResourceGroup); err != nil {
						log.Printf("Failed to send Slack notification: %v", err)
					}
				}
				*confirmedState = monitor.ClusterStateNotFound
			}

			// Trigger cluster creation in a background goroutine
			if !clusterDeployer.IsDeploying() {
				log.Printf("Starting cluster creation for %s...", cfg.ClusterName)
				if slack != nil {
					if err := slack.NotifyDeployStarted(cfg.ClusterName); err != nil {
						log.Printf("Failed to send Slack notification: %v", err)
					}
				}
				go func() {
					err := clusterDeployer.Deploy(ctx, func(line string) {
						if slack != nil {
							// Optionally send progress to slack (not every line to avoid spam)
						}
					})
					if err != nil {
						log.Printf("Cluster creation failed: %v", err)
						if slack != nil {
							if notifyErr := slack.NotifyDeployFailed(cfg.ClusterName, err); notifyErr != nil {
								log.Printf("Failed to send Slack notification: %v", notifyErr)
							}
						}
						// Run cleanup to remove resources from the failed deployment
						log.Printf("Starting cleanup for failed deployment of %s...", cfg.ClusterName)
						if cleanupErr := clusterDeployer.Cleanup(ctx, nil); cleanupErr != nil {
							log.Printf("Cleanup failed: %v", cleanupErr)
						} else {
							log.Printf("Cleanup completed for %s", cfg.ClusterName)
						}
					} else {
						log.Printf("Cluster creation process completed for %s, waiting for monitor to confirm state.", cfg.ClusterName)
					}
				}()
				// Use provisioning interval since we're now creating
				return state, cfg.ProvisioningInterval
			}
			log.Printf("Cluster creation already in progress, skipping...")
			return state, cfg.ProvisioningInterval
		}
		// Still accumulating not-found checks, use unhealthy interval for faster re-check
		return state, cfg.UnhealthyInterval

	case monitor.ClusterStateCreating:
		log.Printf("Cluster %s is being created, will check again soon.", cfg.ClusterName)
		*notFoundCount = 0
		*confirmedState = monitor.ClusterStateCreating
		return state, cfg.ProvisioningInterval

	case monitor.ClusterStateDeleting:
		log.Printf("Cluster %s is being deleted.", cfg.ClusterName)
		*notFoundCount = 0
		*confirmedState = monitor.ClusterStateDeleting
		return state, cfg.ProvisioningInterval

	case monitor.ClusterStateUpgrading:
		log.Printf("Cluster %s is upgrading.", cfg.ClusterName)
		*notFoundCount = 0
		*confirmedState = monitor.ClusterStateUpgrading
		return state, cfg.ProvisioningInterval

	case monitor.ClusterStateFailed:
		log.Printf("Cluster %s is in Failed state.", cfg.ClusterName)
		*notFoundCount = 0
		*confirmedState = monitor.ClusterStateFailed
		return state, cfg.UnhealthyInterval

	default:
		log.Printf("Cluster %s is in state: %s", cfg.ClusterName, state)
		*notFoundCount = 0
		*confirmedState = state
		return state, cfg.UnhealthyInterval
	}
}
