package monitor

import (
	"context"
	"log"

	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v4"
)

// ClusterState represents the current state of the AKS cluster.
type ClusterState string

const (
	ClusterStateNotFound    ClusterState = "NotFound"
	ClusterStateCreating    ClusterState = "Creating"
	ClusterStateSucceeded   ClusterState = "Succeeded"
	ClusterStateDeleting    ClusterState = "Deleting"
	ClusterStateFailed      ClusterState = "Failed"
	ClusterStateUpgrading   ClusterState = "Upgrading"
	ClusterStateOther       ClusterState = "Other"
)

type AKSMonitor struct {
	client         *armcontainerservice.ManagedClustersClient
	subscriptionID string
	resourceGroup  string
	clusterName    string
}

func NewAKSMonitor(subscriptionID, resourceGroup, clusterName string) (*AKSMonitor, error) {
	cred, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		return nil, err
	}

	client, err := armcontainerservice.NewManagedClustersClient(subscriptionID, cred, nil)
	if err != nil {
		return nil, err
	}

	return &AKSMonitor{
		client:         client,
		subscriptionID: subscriptionID,
		resourceGroup:  resourceGroup,
		clusterName:    clusterName,
	}, nil
}

// CheckClusterState returns the current provisioning state of the AKS cluster.
func (m *AKSMonitor) CheckClusterState(ctx context.Context) (ClusterState, error) {
	resp, err := m.client.Get(ctx, m.resourceGroup, m.clusterName, nil)
	if err != nil {
		log.Printf("Failed to get cluster %s: %v", m.clusterName, err)
		return ClusterStateNotFound, nil
	}

	if resp.Properties == nil || resp.Properties.ProvisioningState == nil {
		return ClusterStateOther, nil
	}

	rawState := *resp.Properties.ProvisioningState
	log.Printf("Cluster %s provisioning state: %s", m.clusterName, rawState)

	switch rawState {
	case "Succeeded":
		return ClusterStateSucceeded, nil
	case "Creating":
		return ClusterStateCreating, nil
	case "Deleting":
		return ClusterStateDeleting, nil
	case "Failed":
		return ClusterStateFailed, nil
	case "Upgrading":
		return ClusterStateUpgrading, nil
	default:
		return ClusterStateOther, nil
	}
}
