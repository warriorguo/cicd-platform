package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
	"gorm.io/gorm"
)

type BuildType string

const (
	BuildTypeDockerfile     BuildType = "dockerfile"
	BuildTypeDockerCompose  BuildType = "docker-compose"
	BuildTypeExternalImage  BuildType = "external-image"
)

// SecretMask replaces the value of secret env vars in API responses. Sent back
// on deploy or reload, it means "keep the saved value".
const SecretMask = "********"

type EnvVar struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	IsSecret bool   `json:"is_secret"`
}

type EnvVars []EnvVar

// Masked returns a copy with the values of secret variables hidden.
func (e EnvVars) Masked() EnvVars {
	if e == nil {
		return nil
	}
	out := make(EnvVars, len(e))
	copy(out, e)
	for i := range out {
		if out[i].IsSecret {
			out[i].Value = SecretMask
		}
	}
	return out
}

// Resolve prepares env vars sent by a client to replace the saved ones (e).
// SecretMask becomes the saved value of that secret, and a variable saved as
// secret stays secret, so clients that echo back what they read neither
// overwrite nor expose it.
func (e EnvVars) Resolve(incoming EnvVars) (EnvVars, error) {
	saved := map[string]EnvVar{}
	for _, v := range e {
		if v.IsSecret {
			saved[v.Name] = v
		}
	}
	out := make(EnvVars, len(incoming))
	for i, v := range incoming {
		old, wasSecret := saved[v.Name]
		if v.Value == SecretMask {
			if !wasSecret {
				return nil, fmt.Errorf("env var %q has the masked placeholder as its value, but no secret is saved under that name; send the real value", v.Name)
			}
			v.Value = old.Value
		}
		v.IsSecret = v.IsSecret || wasSecret
		out[i] = v
	}
	return out, nil
}

// Scan implements sql.Scanner interface
func (e *EnvVars) Scan(value interface{}) error {
	if value == nil {
		*e = []EnvVar{}
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return nil
	}
	return json.Unmarshal(bytes, e)
}

// Value implements driver.Valuer interface
func (e EnvVars) Value() (driver.Value, error) {
	if len(e) == 0 {
		return nil, nil
	}
	return json.Marshal(e)
}

type App struct {
	ID               uint      `json:"id" gorm:"primaryKey"`
	Name             string    `json:"name" gorm:"uniqueIndex;not null"`
	GitURL           string    `json:"git_url"`
	DefaultBranch    string    `json:"default_branch" gorm:"default:'main'"`
	BuildType        BuildType `json:"build_type" gorm:"default:'dockerfile'"`
	DockerfilePath   string    `json:"dockerfile_path" gorm:"default:'Dockerfile'"`
	ContextPath      string    `json:"context_path" gorm:"default:'.'"`
	RegistryRepo     string    `json:"registry_repo" gorm:"not null"`
	TargetNamespace  string    `json:"target_namespace" gorm:"not null"`
	TargetDeployName string    `json:"target_deploy_name" gorm:"not null"`
	Replicas         int       `json:"replicas" gorm:"default:1"`
	GitSecretRef     string    `json:"git_secret_ref"`
	RegistrySecretRef string   `json:"registry_secret_ref"`
	ServiceName      string    `json:"service_name"`     // Service name for Ingress
	ServicePort      int       `json:"service_port" gorm:"default:8080"` // Service port for Ingress
	IngressEnabled   bool      `json:"ingress_enabled" gorm:"default:true"` // Whether to create Ingress
	IngressHost      string    `json:"ingress_host"`     // Optional custom host
	ServiceAccount   string    `json:"service_account"`  // Optional ServiceAccount for the deployment
	CPURequest       string    `json:"cpu_request" gorm:"default:'50m'"`       // CPU request for pod containers
	CPULimit         string    `json:"cpu_limit" gorm:"default:'200m'"`        // CPU limit for pod containers
	MemoryRequest    string    `json:"memory_request" gorm:"default:'64Mi'"`   // Memory request for pod containers
	MemoryLimit      string    `json:"memory_limit" gorm:"default:'256Mi'"`    // Memory limit for pod containers
	EnvVars          EnvVars   `json:"env_vars" gorm:"type:jsonb"`
	UDPPort          int       `json:"udp_port" gorm:"default:0"`      // Container UDP port exposed outside the cluster; 0 = none
	UDPNodePort      int       `json:"udp_node_port" gorm:"default:0"` // External node port for UDP; 0 = assigned by Kubernetes, then kept
	NodeName         string    `json:"node_name"`                      // Pin pods to this node (kubernetes.io/hostname); empty = any node
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `json:"-" gorm:"index"`

	Releases []Release `json:"releases,omitempty" gorm:"foreignKey:AppID"`
}

// MarshalJSON masks secret env vars, so no response containing an App (alone
// or nested in a Release) can leak them. The database is unaffected: it stores
// EnvVars through EnvVars.Value.
func (a App) MarshalJSON() ([]byte, error) {
	type plain App
	p := plain(a)
	p.EnvVars = a.EnvVars.Masked()
	return json.Marshal(p)
}

type Release struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	AppID       uint           `json:"app_id" gorm:"not null;index"`
	Branch      string         `json:"branch" gorm:"not null"`
	CommitSHA   string         `json:"commit_sha"`
	ImageTag    string         `json:"image_tag"`
	ImageDigest string         `json:"image_digest"`
	Status      ReleaseStatus  `json:"status" gorm:"default:'pending'"`
	StartedAt   *time.Time     `json:"started_at"`
	FinishedAt  *time.Time     `json:"finished_at"`
	K8sRef      string         `json:"k8s_ref"`
	ErrorMessage string        `json:"error_message" gorm:"type:text"` // Why the release failed, when known
	IngressCreated bool        `json:"ingress_created" gorm:"default:false"` // Track if Ingress was created
	IngressHost    string      `json:"ingress_host"`     // The actual Ingress host used
	IngressPath    string      `json:"ingress_path"`     // The actual Ingress path used
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"-" gorm:"index"`

	App App `json:"app,omitempty" gorm:"foreignKey:AppID"`
}

type ReleaseStatus string

const (
	StatusPending    ReleaseStatus = "pending"
	StatusRunning    ReleaseStatus = "running"
	StatusSuccess    ReleaseStatus = "success"
	StatusFailed     ReleaseStatus = "failed"
	StatusCanceled   ReleaseStatus = "canceled"
	StatusDeploying  ReleaseStatus = "deploying"
	StatusDeployed   ReleaseStatus = "deployed"
)

type Branch struct {
	Name string `json:"name"`
	SHA  string `json:"sha"`
}

type DockerfileValidation struct {
	Valid bool   `json:"valid"`
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
}

type BuildLogStatus string

const (
	BuildLogStatusPending   BuildLogStatus = "pending"
	BuildLogStatusRunning   BuildLogStatus = "running"
	BuildLogStatusCompleted BuildLogStatus = "completed"
	BuildLogStatusFailed    BuildLogStatus = "failed"
)

type BuildLog struct {
	ID            uint           `json:"id" gorm:"primaryKey"`
	ReleaseID     uint           `json:"release_id" gorm:"not null;index"`
	StageName     string         `json:"stage_name" gorm:"not null"`
	TaskRunName   string         `json:"task_run_name"`
	PodName       string         `json:"pod_name"`
	ContainerName string         `json:"container_name"`
	Status        BuildLogStatus `json:"status" gorm:"default:'pending'"`
	LogsContent   string         `json:"logs_content" gorm:"type:text"`
	StartedAt     *time.Time     `json:"started_at"`
	FinishedAt    *time.Time     `json:"finished_at"`
	ErrorMessage  string         `json:"error_message" gorm:"type:text"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	DeletedAt     gorm.DeletedAt `json:"-" gorm:"index"`

	Release Release `json:"release,omitempty" gorm:"foreignKey:ReleaseID"`
}