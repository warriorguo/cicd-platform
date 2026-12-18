// Package tekton embeds the Tekton Pipelines the platform runs, so the backend
// can apply them at startup and every platform release ships its own
// pipeline definitions (no separate kubectl apply).
package tekton

import "embed"

// Pipelines holds the Pipeline manifests applied by the backend on startup.
// Only Pipelines go here: RBAC and other cluster setup stay manual.
//
//go:embed pipeline-build.yaml pipeline-deploy.yaml
var Pipelines embed.FS
