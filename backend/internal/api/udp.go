package api

import (
	"context"
	"fmt"
	"regexp"

	"github.com/gin-gonic/gin"

	"github.com/warriorguo/cicd-platform/backend/internal/k8s"
	"github.com/warriorguo/cicd-platform/backend/internal/models"
)

// networkSettings are the optional UDP / node-placement fields accepted by
// create, deploy and reload. Pointers tell "not sent" apart from "set to zero",
// so a deploy can turn UDP off with "udp_port": 0 or unpin with "node_name": "".
type networkSettings struct {
	UDPPort     *int    `json:"udp_port"`
	UDPNodePort *int    `json:"udp_node_port"`
	NodeName    *string `json:"node_name"`
}

func validPort(p int) bool { return p >= 0 && p <= 65535 }

// nodeNamePattern is a DNS-1123 subdomain, the form Kubernetes node names take.
// It also keeps the value safe to splice into the deploy pipeline's patch.
var nodeNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

// applyTo validates the settings and copies the ones that were sent onto app.
// It reports whether anything changed.
func (s networkSettings) applyTo(app *models.App) (bool, error) {
	if s.UDPPort != nil && !validPort(*s.UDPPort) {
		return false, fmt.Errorf("udp_port must be between 0 and 65535")
	}
	if s.UDPNodePort != nil && !validPort(*s.UDPNodePort) {
		return false, fmt.Errorf("udp_node_port must be between 0 and 65535")
	}
	if s.NodeName != nil && *s.NodeName != "" && (len(*s.NodeName) > 253 || !nodeNamePattern.MatchString(*s.NodeName)) {
		return false, fmt.Errorf("node_name must be a Kubernetes node name (lowercase letters, digits, '-' and '.')")
	}

	changed := false
	if s.UDPPort != nil && *s.UDPPort != app.UDPPort {
		app.UDPPort = *s.UDPPort
		changed = true
	}
	if s.UDPNodePort != nil && *s.UDPNodePort != app.UDPNodePort {
		app.UDPNodePort = *s.UDPNodePort
		changed = true
	}
	if s.NodeName != nil && *s.NodeName != app.NodeName {
		app.NodeName = *s.NodeName
		changed = true
	}
	return changed, nil
}

// effectiveReplicas caps replicas at 1 for apps exposing UDP: their sessions
// live in process memory and externalTrafficPolicy=Local routes each client to
// whichever pod is on the node it hits, so several replicas split sessions.
func effectiveReplicas(app *models.App, replicas int) int {
	if app.UDPPort > 0 && replicas > 1 {
		return 1
	}
	return replicas
}

// syncUDPService makes the cluster match app's UDP settings: it creates or
// updates the UDP Service when udp_port is set and deletes it otherwise. An
// assigned node port is saved back to the app so the address stays stable.
func (h *Handler) syncUDPService(ctx context.Context, app *models.App) error {
	if h.k8sClient == nil {
		return nil
	}
	if app.UDPPort == 0 {
		return h.k8sClient.DeleteUDPService(ctx, app.TargetNamespace, app.TargetDeployName)
	}

	nodePort, err := h.k8sClient.EnsureUDPService(ctx, &k8s.UDPServiceConfig{
		Namespace:  app.TargetNamespace,
		AppName:    app.Name,
		DeployName: app.TargetDeployName,
		Port:       app.UDPPort,
		NodePort:   app.UDPNodePort,
	})
	if err != nil {
		return err
	}
	if nodePort != app.UDPNodePort {
		app.UDPNodePort = nodePort
		if err := h.db.Model(app).Update("udp_node_port", nodePort).Error; err != nil {
			return fmt.Errorf("failed to save assigned UDP node port: %w", err)
		}
	}
	return nil
}

// udpInfo describes how clients reach the app over UDP, or nil when it has none.
func (h *Handler) udpInfo(app *models.App) gin.H {
	if app.UDPPort == 0 {
		return nil
	}
	info := gin.H{
		"port":                    app.UDPPort,
		"node_port":               app.UDPNodePort,
		"node_name":               app.NodeName,
		"service_name":            k8s.UDPServiceName(app.TargetDeployName),
		"external_traffic_policy": "Local",
	}
	if h.config.UDP.PublicHost != "" && app.UDPNodePort != 0 {
		info["address"] = fmt.Sprintf("%s:%d", h.config.UDP.PublicHost, app.UDPNodePort)
	}
	return info
}
