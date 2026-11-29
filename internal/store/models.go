package store

import (
	"time"

	"swagger-hub/internal/changelog"
	"swagger-hub/internal/model"
)

// Roles and statuses (mirroring the CHECK constraints).
const (
	RoleAdmin     = "admin"
	RoleDeveloper = "developer"
	RoleViewer    = "viewer"

	StatusActive   = "active"
	StatusInactive = "inactive"
)

// Preferences are per-user UI settings.
type Preferences struct {
	DefaultEnv string `json:"default_env,omitempty"`
	JSONIndent int    `json:"json_indent,omitempty"`
}

// User is a Swagger Hub account. PasswordHash is never serialized.
type User struct {
	ID           int64       `json:"id"`
	Name         string      `json:"name"`
	Email        string      `json:"email"`
	PasswordHash string      `json:"-"`
	Role         string      `json:"role"`
	Status       string      `json:"status"`
	AvatarURL    string      `json:"avatar_url"`
	Preferences  Preferences `json:"preferences"`
	LastLoginAt  *time.Time  `json:"last_login_at"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
	// SessionVersion is in every session token; a password reset raises it, ending older sessions.
	SessionVersion int `json:"-"`
}

// UserUpdate is a partial update; nil fields are left unchanged.
type UserUpdate struct {
	Name        *string
	Email       *string
	AvatarURL   *string
	Role        *string
	Status      *string
	Preferences *Preferences
}

// Project is a project's metadata. The raw and generated documents are loaded separately.
type Project struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	Slug          string    `json:"slug"`
	Description   string    `json:"description"`
	Version       string    `json:"version"`
	SourceFormat  string    `json:"source_format"`
	EndpointCount int       `json:"endpoint_count"`
	CreatedBy     *int64    `json:"created_by"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ProjectSummary adds list-page aggregates to a Project.
type ProjectSummary struct {
	Project
	MethodCounts map[string]int `json:"method_counts"`
	EnvCount     int            `json:"env_count"`
	// MyRole is the caller's project role (admins: editor).
	MyRole string `json:"my_role"`
}

// NewProject is the input for CreateProject.
type NewProject struct {
	Name          string
	Slug          string
	Description   string
	Version       string
	SourceFormat  string
	RawJSON       []byte
	SpecJSON      []byte
	EndpointCount int
	CreatedBy     *int64
}

// ProjectMetaUpdate is a partial update of name, description and version.
type ProjectMetaUpdate struct {
	Name        *string
	Description *string
	Version     *string
}

// SpecUpdate replaces a project's documents after a re-import.
type SpecUpdate struct {
	Version       string
	SourceFormat  string
	RawJSON       []byte
	SpecJSON      []byte
	EndpointCount int
}

// ProjectFilter narrows ListProjects. Source "openapi" also matches Swagger 2 projects.
type ProjectFilter struct {
	Q      string
	Source string
	Limit  int
	// Access limits the list to the projects the caller may see.
	Access Access
}

// Environment is one per-project environment.
// EnvAuth tells Try It Out how to get a token: send EndpointID (with the environment's variables),
// read the value at TokenPath in the JSON response, and put it in Variable for this user only.
type EnvAuth struct {
	EndpointID int64  `json:"endpoint_id"`
	TokenPath  string `json:"token_path"`
	Variable   string `json:"variable"`
}

type Environment struct {
	ID             int64            `json:"id"`
	ProjectID      int64            `json:"project_id"`
	Name           string           `json:"env_name"`
	BaseURL        string           `json:"base_url"`
	Variables      []model.Variable `json:"variables"`
	DefaultHeaders []model.HeaderKV `json:"default_headers"`
	// Auth is the login helper: which endpoint returns a token for Try It Out (nil when not set up).
	Auth      *EnvAuth  `json:"auth"`
	IsActive  bool      `json:"is_active"`
	SortOrder int       `json:"sort_order"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Import is one entry in the import history.
type Import struct {
	ID             int64     `json:"id"`
	ProjectID      int64     `json:"project_id"`
	ProjectName    string    `json:"project_name"`
	ProjectSlug    string    `json:"project_slug"`
	Version        string    `json:"version"`
	SourceFormat   string    `json:"source_format"`
	EndpointCount  int       `json:"endpoint_count"`
	ImportedBy     *int64    `json:"imported_by"`
	ImportedByName string    `json:"imported_by_name"`
	CreatedAt      time.Time `json:"created_at"`
	// Changes is what this import changed in the project (nil for imports older than the changelog).
	Changes *changelog.Changelog `json:"changes,omitempty"`
}

// DashboardCounts are the dashboard's metric cards.
type DashboardCounts struct {
	Projects           int `json:"projects"`
	Endpoints          int `json:"endpoints"`
	RecentImports      int `json:"recent_imports"`
	ActiveEnvironments int `json:"active_environments"`
}

// SearchHit is a search result: a project, or an endpoint inside a project.
type SearchHit struct {
	Kind        string `json:"kind"` // "project" or "endpoint"
	ProjectID   int64  `json:"project_id"`
	ProjectName string `json:"project_name"`
	EndpointID  int64  `json:"endpoint_id,omitempty"`
	Method      string `json:"method,omitempty"`
	Path        string `json:"path,omitempty"`
	Summary     string `json:"summary,omitempty"`
}

// Project roles (project_members.role). Admins act as editors on every project.
const (
	ProjectRoleViewer = "viewer"
	ProjectRoleEditor = "editor"
)

// Access limits a query to the projects one user may see: projects they are a member of, or
// every project when All is set (admins).
type Access struct {
	UserID int64
	All    bool
}

// Member is one user's access to one project, with the user's details for display.
type Member struct {
	ProjectID   int64     `json:"project_id"`
	UserID      int64     `json:"user_id"`
	Role        string    `json:"role"`
	Name        string    `json:"name"`
	Email       string    `json:"email"`
	AvatarURL   string    `json:"avatar_url"`
	UserRole    string    `json:"user_role"`
	Status      string    `json:"status"`
	AddedByName string    `json:"added_by_name"`
	CreatedAt   time.Time `json:"created_at"`
}
