package k8s

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestBuildUDPService(t *testing.T) {
	svc := BuildUDPService(&UDPServiceConfig{
		Namespace: "games", AppName: "relay", DeployName: "relay", Port: 9050, NodePort: 30950,
	})

	if svc.Name != "relay-udp" || svc.Namespace != "games" {
		t.Fatalf("unexpected name %s/%s", svc.Namespace, svc.Name)
	}
	if svc.Spec.Type != corev1.ServiceTypeNodePort {
		t.Errorf("type = %s, want NodePort", svc.Spec.Type)
	}
	// Local is what keeps the client's source address: no SNAT by kube-proxy.
	if svc.Spec.ExternalTrafficPolicy != corev1.ServiceExternalTrafficPolicyLocal {
		t.Errorf("externalTrafficPolicy = %s, want Local", svc.Spec.ExternalTrafficPolicy)
	}
	if svc.Spec.Selector["app"] != "relay" {
		t.Errorf("selector = %v", svc.Spec.Selector)
	}
	if len(svc.Spec.Ports) != 1 {
		t.Fatalf("ports = %v", svc.Spec.Ports)
	}
	p := svc.Spec.Ports[0]
	if p.Protocol != corev1.ProtocolUDP || p.Port != 9050 || p.TargetPort.IntValue() != 9050 || p.NodePort != 30950 {
		t.Errorf("port = %+v", p)
	}
	if svc.Annotations["cicd.platform/app"] != "relay" {
		t.Errorf("owner annotation missing: %v", svc.Annotations)
	}
}
