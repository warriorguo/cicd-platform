package k8s

import (
	"testing"

	"github.com/warriorguo/cicd-platform/tekton"
)

func TestLoadEmbeddedPipelines(t *testing.T) {
	pipelines, err := LoadPipelines(tekton.Pipelines, "runners-x")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, p := range pipelines {
		names[p.GetName()] = true
		if p.GetNamespace() != "runners-x" {
			t.Errorf("%s namespace = %s, want the configured one", p.GetName(), p.GetNamespace())
		}
	}
	if !names["cicd-build"] || !names["cicd-deploy"] || len(pipelines) != 2 {
		t.Errorf("pipelines = %v, want cicd-build and cicd-deploy", names)
	}
}
