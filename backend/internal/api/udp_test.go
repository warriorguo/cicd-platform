package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/warriorguo/cicd-platform/backend/internal/git"
	"github.com/warriorguo/cicd-platform/backend/internal/models"
)

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func TestNetworkSettingsApplyTo(t *testing.T) {
	app := models.App{UDPPort: 9050, UDPNodePort: 30950, NodeName: "node-a"}

	changed, err := networkSettings{}.applyTo(&app)
	require.NoError(t, err)
	assert.False(t, changed, "fields not sent leave the app alone")
	assert.Equal(t, 9050, app.UDPPort)

	changed, err = networkSettings{UDPPort: intPtr(0), NodeName: strPtr("")}.applyTo(&app)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 0, app.UDPPort, "0 turns UDP off")
	assert.Equal(t, "", app.NodeName, "empty string unpins")
	assert.Equal(t, 30950, app.UDPNodePort, "node port kept for when UDP is turned back on")

	for _, bad := range []networkSettings{
		{UDPPort: intPtr(-1)},
		{UDPPort: intPtr(70000)},
		{UDPNodePort: intPtr(65536)},
		{NodeName: strPtr("Node_A")},
		{NodeName: strPtr(`x"}}}`)},
		{NodeName: strPtr("a b")},
	} {
		before := app
		_, err := bad.applyTo(&app)
		assert.Error(t, err)
		assert.Equal(t, before, app, "invalid settings change nothing")
	}

	_, err = networkSettings{NodeName: strPtr("k3s-worker-1.lan")}.applyTo(&app)
	assert.NoError(t, err)
}

func TestEffectiveReplicas(t *testing.T) {
	udp := &models.App{UDPPort: 9050}
	plain := &models.App{}
	assert.Equal(t, 1, effectiveReplicas(udp, 3))
	assert.Equal(t, 0, effectiveReplicas(udp, 0), "scaling to zero stays allowed")
	assert.Equal(t, 3, effectiveReplicas(plain, 3))
}

func TestCreateAppWithUDP(t *testing.T) {
	db := setupTestDB()
	router := setupTestRouter(db)

	post := func(body map[string]interface{}) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/apps", bytes.NewBuffer(b))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	w := post(map[string]interface{}{
		"name": "relay", "git_url": "https://github.com/test/relay.git", "service_port": 9100,
		"udp_port": 9050, "udp_node_port": 30950, "node_name": "node-a",
	})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var app models.App
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &app))
	assert.Equal(t, 9050, app.UDPPort)
	assert.Equal(t, 30950, app.UDPNodePort)
	assert.Equal(t, "node-a", app.NodeName)
	assert.Equal(t, 9100, app.ServicePort, "HTTP port coexists with UDP")

	w = post(map[string]interface{}{
		"name": "relay-img", "build_type": "external-image", "external_image": "relay:1", "udp_port": 9050,
	})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &app))
	assert.Equal(t, 9050, app.UDPPort)

	w = post(map[string]interface{}{"name": "bad", "git_url": "https://github.com/test/x.git", "udp_port": 99999})
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestScaleRefusesMultipleReplicasForUDPApps(t *testing.T) {
	db := setupTestDB()
	gin.SetMode(gin.TestMode)
	handler := NewHandler(db, git.NewClient(), nil, setupTestConfig())
	r := gin.New()
	r.POST("/api/apps/:id/scale", handler.ScaleDeployment)

	app := models.App{Name: "relay", RegistryRepo: "r/relay", TargetNamespace: "default", TargetDeployName: "relay", UDPPort: 9050}
	require.NoError(t, db.Create(&app).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/apps/"+strconv.Itoa(int(app.ID))+"/scale", bytes.NewBufferString(`{"replicas":2}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "single replica")
}

func TestUDPInfo(t *testing.T) {
	cfg := setupTestConfig()
	h := NewHandler(nil, nil, nil, cfg)
	assert.Nil(t, h.udpInfo(&models.App{}))

	app := &models.App{TargetDeployName: "relay", UDPPort: 9050, UDPNodePort: 30950}
	info := h.udpInfo(app)
	assert.Equal(t, "relay-udp", info["service_name"])
	assert.NotContains(t, info, "address", "no public host configured")

	cfg.UDP.PublicHost = "relay.example.com"
	assert.Equal(t, "relay.example.com:30950", h.udpInfo(app)["address"])
}
