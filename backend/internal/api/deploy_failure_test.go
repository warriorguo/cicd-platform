package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/warriorguo/cicd-platform/backend/internal/models"
)

func TestSecretEnvVarsAreMaskedAndKept(t *testing.T) {
	db := setupTestDB()
	gin.SetMode(gin.TestMode)
	h := NewHandler(db, nil, nil, setupTestConfig())
	r := gin.New()
	r.GET("/apps", h.ListApps)
	r.GET("/apps/:id", h.GetApp)
	r.GET("/releases/:id", h.GetRelease)
	r.POST("/releases/:id/deploy", h.DeployRelease)

	app := models.App{Name: "a", RegistryRepo: "r", TargetNamespace: "default", TargetDeployName: "a"}
	require.NoError(t, db.Create(&app).Error)

	do := func(method, path string, body interface{}) *httptest.ResponseRecorder {
		data, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(data)))
		return w
	}
	deploy := func(env []gin.H) *httptest.ResponseRecorder {
		release := models.Release{AppID: app.ID, Branch: "main", ImageTag: "r:1", Status: models.StatusSuccess}
		require.NoError(t, db.Create(&release).Error)
		w := do("POST", fmt.Sprintf("/releases/%d/deploy", release.ID), gin.H{"env_vars": env})
		// No K8s client: the simulated deploy would keep the app busy
		db.Model(&models.Release{}).Where("id = ?", release.ID).Update("status", models.StatusFailed)
		return w
	}
	saved := func() models.EnvVars {
		var a models.App
		require.NoError(t, db.First(&a, app.ID).Error)
		return a.EnvVars
	}

	w := deploy([]gin.H{{"name": "KEY", "value": "s3cret", "is_secret": true}, {"name": "LEVEL", "value": "info"}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "s3cret")
	assert.Equal(t, "s3cret", saved()[0].Value)
	for _, path := range []string{"/apps", "/apps/1", "/releases/1"} {
		body := do("GET", path, nil).Body.String()
		assert.NotContains(t, body, "s3cret", path)
		assert.Contains(t, body, models.SecretMask, path)
		assert.Contains(t, body, "info", path)
	}

	// Echoing the masked value back, even without is_secret, keeps the secret
	w = deploy([]gin.H{{"name": "KEY", "value": models.SecretMask}, {"name": "LEVEL", "value": "debug"}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, models.EnvVars{{Name: "KEY", Value: "s3cret", IsSecret: true}, {Name: "LEVEL", Value: "debug"}}, saved())

	// A placeholder with nothing behind it must not be deployed literally
	w = deploy([]gin.H{{"name": "RENAMED", "value": models.SecretMask, "is_secret": true}})
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "s3cret", saved()[0].Value)
}

func TestMaskSecretEnv(t *testing.T) {
	secret := map[string]interface{}{"name": "KEY", "value": "s3cret"}
	plain := map[string]interface{}{"name": "LEVEL", "value": "info"}
	maskSecretEnv(map[string]interface{}{"containers": []interface{}{
		map[string]interface{}{"environment": []interface{}{secret, plain}},
		map[string]interface{}{"name": "no-env"},
	}}, models.EnvVars{{Name: "KEY", IsSecret: true}, {Name: "LEVEL"}})
	assert.Equal(t, models.SecretMask, secret["value"])
	assert.Equal(t, "info", plain["value"])
}

func TestLogTail(t *testing.T) {
	assert.Equal(t, "", logTail("\n \n"))
	assert.Equal(t, "3\n4\n5\n6\nERROR: x", logTail("1\n2\n3\n4\n5\n\n6\nERROR: x\n"))
	assert.Len(t, []rune(logTail(strings.Repeat("错", 3000))), failureReasonRunes)
}
