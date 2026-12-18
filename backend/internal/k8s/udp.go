package k8s

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// UDPServiceConfig describes the externally reachable UDP Service of an app.
type UDPServiceConfig struct {
	Namespace  string
	AppName    string
	DeployName string // Deployment name; pods are selected by app=<DeployName>
	Port       int    // Container UDP port
	NodePort   int    // External node port; 0 lets Kubernetes pick one
}

// UDPServiceName is the name of the UDP Service created for a deployment.
func UDPServiceName(deployName string) string {
	return deployName + "-udp"
}

// BuildUDPService returns the desired Service object.
//
// The Service is a NodePort with externalTrafficPolicy=Local: kube-proxy then
// forwards external packets only to pods on the receiving node and does not
// SNAT them, so the application sees the client's real source IP:port. That is
// what NAT hole punching needs; the cost is that packets reaching a node
// without a pod are dropped, which is why such apps run one replica and are
// usually pinned to a node.
func BuildUDPService(cfg *UDPServiceConfig) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      UDPServiceName(cfg.DeployName),
			Namespace: cfg.Namespace,
			Labels: map[string]string{
				"app":        cfg.DeployName,
				"managed-by": "cicd-platform",
			},
			Annotations: map[string]string{
				"cicd.platform/app":       cfg.AppName,
				"cicd.platform/updatedAt": time.Now().Format(time.RFC3339),
			},
		},
		Spec: corev1.ServiceSpec{
			Type:                  corev1.ServiceTypeNodePort,
			ExternalTrafficPolicy: corev1.ServiceExternalTrafficPolicyLocal,
			Selector:              map[string]string{"app": cfg.DeployName},
			Ports: []corev1.ServicePort{
				{
					Name:       "udp",
					Protocol:   corev1.ProtocolUDP,
					Port:       int32(cfg.Port),
					TargetPort: intstr.FromInt32(int32(cfg.Port)),
					NodePort:   int32(cfg.NodePort),
				},
			},
		},
	}
}

// EnsureUDPService creates or updates the app's UDP Service and returns the
// node port it ended up with (the assigned one when cfg.NodePort is 0).
func (c *Client) EnsureUDPService(ctx context.Context, cfg *UDPServiceConfig) (int, error) {
	svcClient := c.clientset.CoreV1().Services(cfg.Namespace)
	desired := BuildUDPService(cfg)

	existing, err := svcClient.Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if !errors.IsNotFound(err) {
			return 0, fmt.Errorf("failed to check existing UDP service: %w", err)
		}
		created, err := svcClient.Create(ctx, desired, metav1.CreateOptions{})
		if err != nil {
			return 0, fmt.Errorf("failed to create UDP service: %w", err)
		}
		return int(created.Spec.Ports[0].NodePort), nil
	}

	if owner, ok := existing.Annotations["cicd.platform/app"]; ok && owner != cfg.AppName {
		return 0, fmt.Errorf("service %s is owned by another app: %s", existing.Name, owner)
	}

	// Keep the node port already allocated unless a specific one is requested,
	// so the external address stays the same across deploys.
	if desired.Spec.Ports[0].NodePort == 0 {
		for _, p := range existing.Spec.Ports {
			if p.Protocol == corev1.ProtocolUDP && p.NodePort != 0 {
				desired.Spec.Ports[0].NodePort = p.NodePort
				break
			}
		}
	}

	existing.Labels = desired.Labels
	existing.Annotations = desired.Annotations
	existing.Spec.Type = desired.Spec.Type
	existing.Spec.ExternalTrafficPolicy = desired.Spec.ExternalTrafficPolicy
	existing.Spec.Selector = desired.Spec.Selector
	existing.Spec.Ports = desired.Spec.Ports

	updated, err := svcClient.Update(ctx, existing, metav1.UpdateOptions{})
	if err != nil {
		return 0, fmt.Errorf("failed to update UDP service: %w", err)
	}
	return int(updated.Spec.Ports[0].NodePort), nil
}

// DeleteUDPService removes the app's UDP Service; a missing Service is not an error.
func (c *Client) DeleteUDPService(ctx context.Context, namespace, deployName string) error {
	err := c.clientset.CoreV1().Services(namespace).Delete(ctx, UDPServiceName(deployName), metav1.DeleteOptions{})
	if err != nil && !errors.IsNotFound(err) {
		return fmt.Errorf("failed to delete UDP service: %w", err)
	}
	return nil
}
