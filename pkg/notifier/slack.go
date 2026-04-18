package notifier

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type SlackNotifier struct {
	webhookURL string
	client     *http.Client
}

func NewSlackNotifier(webhookURL string) *SlackNotifier {
	return &SlackNotifier{
		webhookURL: webhookURL,
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

type slackMessage struct {
	Text string `json:"text"`
}

func (s *SlackNotifier) Send(message string) error {
	msg := slackMessage{Text: message}
	body, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal slack message: %w", err)
	}

	resp, err := s.client.Post(s.webhookURL, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to send slack notification: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("slack webhook returned status %d", resp.StatusCode)
	}

	return nil
}

func (s *SlackNotifier) NotifyClusterDown(clusterName, resourceGroup string) error {
	msg := fmt.Sprintf(":rotating_light: *ARO-HCP Cluster Alert*\nCluster `%s` in resource group `%s` is no longer available.",
		clusterName, resourceGroup)
	return s.Send(msg)
}

func (s *SlackNotifier) NotifyClusterRecovered(clusterName, resourceGroup string) error {
	msg := fmt.Sprintf(":white_check_mark: *ARO-HCP Cluster Recovered*\nCluster `%s` in resource group `%s` is back online.",
		clusterName, resourceGroup)
	return s.Send(msg)
}

func (s *SlackNotifier) NotifyDeployStarted(clusterName string) error {
	msg := fmt.Sprintf(":rocket: *ARO-HCP Deploy Started*\nRedeploying cluster `%s`...", clusterName)
	return s.Send(msg)
}

func (s *SlackNotifier) NotifyDeploySuccess(clusterName string) error {
	msg := fmt.Sprintf(":white_check_mark: *ARO-HCP Deploy Success*\nCluster `%s` has been successfully redeployed.", clusterName)
	return s.Send(msg)
}

func (s *SlackNotifier) NotifyDeployFailed(clusterName string, deployErr error) error {
	msg := fmt.Sprintf(":x: *ARO-HCP Deploy Failed*\nFailed to redeploy cluster `%s`.\nError: %s", clusterName, deployErr.Error())
	return s.Send(msg)
}
