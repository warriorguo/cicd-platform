package k8s

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/warriorguo/cicd-platform/backend/internal/models"
	"github.com/warriorguo/cicd-platform/tekton"
)

// Stands in for kubectl: records calls and the files it is given.
const fakeKubectl = `#!/bin/bash
echo "$*" >> "$FAKE_DIR/calls"
case "$1" in
  get) [ "$2" = deployment ] && cat "$FAKE_DIR/current.json"; exit 0 ;;
  patch) cp "${@: -1}" "$FAKE_DIR/sent.json"; exit "${FAKE_WRITE_EXIT:-0}" ;;
  apply) cp "${@: -1}" "$FAKE_DIR/sent.json"; exit "${FAKE_WRITE_EXIT:-0}" ;;
  rollout) exit "${FAKE_ROLLOUT_EXIT:-0}" ;;
esac
`

type scriptRun struct {
	output string
	calls  string
	sent   map[string]interface{}
	err    error
}

// runDeployScript runs the embedded deploy script with a fake kubectl.
func runDeployScript(t *testing.T, current string, envVars models.EnvVars, extra ...string) scriptRun {
	t.Helper()
	for _, tool := range []string{"bash", "jq", "base64"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	pipelines, err := LoadPipelines(tekton.Pipelines, "x")
	require.NoError(t, err)
	var script string
	for _, p := range pipelines {
		if p.GetName() == "cicd-deploy" {
			tasks, _, _ := unstructured.NestedSlice(p.Object, "spec", "tasks")
			steps, _, _ := unstructured.NestedSlice(tasks[0].(map[string]interface{}), "taskSpec", "steps")
			script = steps[0].(map[string]interface{})["script"].(string)
		}
	}
	require.NotEmpty(t, script)
	require.NotContains(t, script, "$(params.", "params must arrive as env vars")

	encoded, err := encodeEnvVars(envVars)
	require.NoError(t, err)
	dir := t.TempDir()
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755))
	}
	write("kubectl", fakeKubectl)
	write("current.json", current)
	write("script.sh", script)

	cmd := exec.Command("bash", filepath.Join(dir, "script.sh"))
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "FAKE_DIR="+dir,
		"DEPLOYMENT_NAME=web", "NAMESPACE=apps", "IMAGE=repo/web:new", "REPLICAS=2",
		"ENV_VARS_B64="+encoded, "SERVICE_PORT=8080", "SERVICE_ACCOUNT=", "NODE_NAME=",
		"CPU_REQUEST=50m", "CPU_LIMIT=200m", "MEMORY_REQUEST=64Mi", "MEMORY_LIMIT=256Mi")
	cmd.Env = append(cmd.Env, extra...)
	out, runErr := cmd.CombinedOutput()

	run := scriptRun{output: string(out), err: runErr}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	run.calls = string(calls)
	if data, err := os.ReadFile(filepath.Join(dir, "sent.json")); err == nil {
		require.NoError(t, json.Unmarshal(data, &run.sent))
	}
	return run
}

func podSpec(t *testing.T, deployment map[string]interface{}) map[string]interface{} {
	t.Helper()
	spec, found, err := unstructured.NestedMap(deployment, "spec", "template", "spec")
	require.NoError(t, err)
	require.True(t, found)
	return spec
}

func envOf(container interface{}) map[string]string {
	out := map[string]string{}
	env, _ := container.(map[string]interface{})["env"].([]interface{})
	for _, e := range env {
		item := e.(map[string]interface{})
		out[item["name"].(string)], _ = item["value"].(string)
	}
	return out
}

var trickyEnv = models.EnvVars{
	{Name: "KEY_JSON", Value: `{"type":"service_account","private_key":"-----BEGIN-----\nab+/=\n-----END-----\n"}`, IsSecret: true},
	{Name: "QUOTES", Value: `it's "quoted" \ and \\ back`},
	{Name: "NEWLINES", Value: "a\n\tb\n"},
	{Name: "SHELL", Value: "$(params.image-tag) $(id) `id` ${HOME} $$ ; EOFYAML"},
	{Name: "UNICODE", Value: "中文 😀 --env=x=y"},
	{Name: "EMPTY", Value: ""},
}

const existing = `{"spec":{"template":{"spec":{"containers":[
  {"name":"web","image":"repo/web:old","ports":[{"containerPort":8080}],"env":[{"name":"KEEP","value":"1"},{"name":"QUOTES","value":"old"}]},
  {"name":"side","image":"repo/web:old"}]}}}}`

func TestDeployScriptUpdatesInOnePatch(t *testing.T) {
	run := runDeployScript(t, existing, trickyEnv)
	require.NoError(t, run.err, run.output)

	// Exactly one write, carrying image and env together
	assert.Equal(t, 1, strings.Count(run.calls, "patch deployment"))
	for _, verb := range []string{"set ", "scale ", "apply ", "restart"} {
		assert.NotContains(t, run.calls, verb)
	}

	spec := podSpec(t, run.sent)
	containers := spec["containers"].([]interface{})
	require.Len(t, containers, 2)
	want := map[string]string{"KEEP": "1"}
	for _, e := range trickyEnv {
		want[e.Name] = e.Value
	}
	assert.Equal(t, want, envOf(containers[0]))
	delete(want, "KEEP")
	assert.Equal(t, want, envOf(containers[1]))

	first := containers[0].(map[string]interface{})
	assert.Equal(t, "repo/web:new", first["image"])
	assert.NotEmpty(t, first["ports"], "untouched fields must survive the patch")
	assert.NotEmpty(t, first["resources"])
	hostname, present := spec["nodeSelector"].(map[string]interface{})["kubernetes.io/hostname"]
	assert.True(t, present && hostname == nil, "null drops an earlier pin")
	assert.NotContains(t, spec, "serviceAccountName")

	assert.NotContains(t, run.output, "service_account", "values must not reach the log")
}

func TestDeployScriptCreatesWithEnv(t *testing.T) {
	run := runDeployScript(t, "", trickyEnv, "NODE_NAME=node-1", "SERVICE_ACCOUNT=sa")
	require.NoError(t, run.err, run.output)
	items := run.sent["items"].([]interface{})
	require.Len(t, items, 2)
	for i, target := range []interface{}{&appsv1.Deployment{}, &corev1.Service{}} {
		data, err := json.Marshal(items[i])
		require.NoError(t, err)
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		require.NoError(t, dec.Decode(target), "must be a valid Kubernetes object")
	}
	spec := podSpec(t, items[0].(map[string]interface{}))
	env := envOf(spec["containers"].([]interface{})[0])
	for _, e := range trickyEnv {
		assert.Equal(t, e.Value, env[e.Name], e.Name)
	}
	assert.Equal(t, "sa", spec["serviceAccountName"])
	assert.Equal(t, map[string]interface{}{"kubernetes.io/hostname": "node-1"}, spec["nodeSelector"])
}

func TestDeployScriptFailures(t *testing.T) {
	run := runDeployScript(t, existing, nil, "FAKE_WRITE_EXIT=1")
	assert.Error(t, run.err)
	assert.Contains(t, run.output, "ERROR: Kubernetes rejected the update; deployment not changed")
	assert.NotContains(t, run.calls, "rollout")

	run = runDeployScript(t, existing, nil, "ENV_VARS_B64=bm90IGpzb24=")
	assert.Error(t, run.err)
	assert.Contains(t, run.output, "deployment not changed")
	assert.Empty(t, run.calls, "bad input must be caught before touching the cluster")

	run = runDeployScript(t, existing, nil, "FAKE_ROLLOUT_EXIT=1")
	assert.Error(t, run.err)
	assert.Contains(t, run.output, "new pods did not become ready")
}
