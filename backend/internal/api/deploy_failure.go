package api

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/warriorguo/cicd-platform/backend/internal/models"
)

const (
	failureReasonLines = 5
	failureReasonRunes = 1000
)

// failDeploy marks a release as failed and records why.
func (h *Handler) failDeploy(release *models.Release, reason string) {
	now := time.Now()
	release.Status = models.StatusFailed
	release.FinishedAt = &now
	release.ErrorMessage = strings.TrimSpace(reason)
	if err := h.db.Save(release).Error; err != nil {
		log.Printf("Failed to save failure of release %d: %v", release.ID, err)
	}
}

// captureDeployFailure stores the logs of a failed deploy PipelineRun as build
// logs of the release and returns a short reason. It must run before the
// PipelineRun is cleaned up, since that deletes the pods holding the logs.
func (h *Handler) captureDeployFailure(ctx context.Context, releaseID uint, pipelineRunName string) string {
	taskRuns, err := h.k8sClient.GetTaskRunsForPipelineRun(ctx, pipelineRunName)
	if err != nil {
		log.Printf("Failed to list TaskRuns of %s: %v", pipelineRunName, err)
	}
	for i := range taskRuns {
		h.createOrUpdateBuildLog(releaseID, &taskRuns[i], h.mapTaskRunStatus(taskRuns[i].Status))
		h.captureBuildLogs(releaseID, &taskRuns[i])
	}
	for i := range taskRuns {
		var buildLog models.BuildLog
		if err := h.db.Where("release_id = ? AND task_run_name = ? AND logs_content <> ''", releaseID, taskRuns[i].TaskRunName).
			Order("id DESC").First(&buildLog).Error; err == nil {
			if reason := logTail(buildLog.LogsContent); reason != "" {
				return reason
			}
		}
	}

	// No step produced output (rejected run, unschedulable pod, image pull...)
	message, err := h.k8sClient.GetPipelineRunMessage(ctx, pipelineRunName)
	if err != nil {
		log.Printf("Failed to read the failure message of %s: %v", pipelineRunName, err)
	}
	if message != "" {
		return message
	}
	return "Deploy pipeline run " + pipelineRunName + " failed without output"
}

// logTail returns the last few non-empty lines of a log, capped in length.
func logTail(logs string) string {
	var lines []string
	for _, line := range strings.Split(logs, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > failureReasonLines {
		lines = lines[len(lines)-failureReasonLines:]
	}
	tail := []rune(strings.Join(lines, "\n"))
	if len(tail) > failureReasonRunes {
		tail = tail[len(tail)-failureReasonRunes:]
	}
	return string(tail)
}

// maskSecretEnv hides the values of the app's secret env vars in a pod
// description from k8s.Client.GetPodDescribe.
func maskSecretEnv(describe map[string]interface{}, envVars models.EnvVars) {
	secret := map[string]bool{}
	for _, e := range envVars {
		if e.IsSecret {
			secret[e.Name] = true
		}
	}
	containers, _ := describe["containers"].([]interface{})
	for _, c := range containers {
		container, _ := c.(map[string]interface{})
		environment, _ := container["environment"].([]interface{})
		for _, e := range environment {
			if env, ok := e.(map[string]interface{}); ok {
				if name, _ := env["name"].(string); secret[name] {
					env["value"] = models.SecretMask
				}
			}
		}
	}
}
