package k8s

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

var pipelineGVR = schema.GroupVersionResource{Group: "tekton.dev", Version: "v1", Resource: "pipelines"}

// LoadPipelines parses every YAML file in fsys into Tekton Pipeline objects,
// placing them in namespace (the configured pipeline namespace wins over the
// one written in the file).
func LoadPipelines(fsys fs.FS, namespace string) ([]*unstructured.Unstructured, error) {
	files, err := fs.Glob(fsys, "*.yaml")
	if err != nil {
		return nil, err
	}
	var out []*unstructured.Unstructured
	for _, f := range files {
		data, err := fs.ReadFile(fsys, f)
		if err != nil {
			return nil, err
		}
		dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
		for {
			obj := &unstructured.Unstructured{}
			if err := dec.Decode(&obj.Object); err != nil {
				if err == io.EOF {
					break
				}
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			if len(obj.Object) == 0 {
				continue
			}
			if obj.GetAPIVersion() != "tekton.dev/v1" || obj.GetKind() != "Pipeline" {
				return nil, fmt.Errorf("%s: expected tekton.dev/v1 Pipeline, got %s %s", f, obj.GetAPIVersion(), obj.GetKind())
			}
			obj.SetNamespace(namespace)
			out = append(out, obj)
		}
	}
	return out, nil
}

// SyncPipelines server-side applies the given Pipelines into the client's
// pipeline namespace and returns the names applied. Running PipelineRuns are
// unaffected: Tekton copies the Pipeline spec into each run when it starts.
func (c *Client) SyncPipelines(ctx context.Context, fsys fs.FS) ([]string, error) {
	pipelines, err := LoadPipelines(fsys, c.namespace)
	if err != nil {
		return nil, err
	}
	var applied []string
	for _, p := range pipelines {
		_, err := c.dynamicClient.Resource(pipelineGVR).Namespace(c.namespace).Apply(
			ctx, p.GetName(), p, metav1.ApplyOptions{FieldManager: "cicd-platform", Force: true})
		if err != nil {
			return applied, fmt.Errorf("failed to apply Pipeline %s: %w", p.GetName(), err)
		}
		applied = append(applied, p.GetName())
	}
	return applied, nil
}
