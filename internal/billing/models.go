// Package billing stores model configuration and accounts for model usage.
package billing

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/whippet/corgi/internal/platform/crypto"
)

type Store struct {
	pool *pgxpool.Pool
	key  []byte
}

var ErrInvalid = errors.New("billing: invalid configuration or input")

func New(pool *pgxpool.Pool, key []byte) (*Store, error) {
	if pool == nil || len(key) != 32 {
		return nil, ErrInvalid
	}
	return &Store{pool, bytes.Clone(key)}, nil
}

type ModelProvider struct {
	WorkspaceID, ProviderID, Name, Endpoint string
	Enabled                                 bool
}

// PostgreSQL text cannot contain NUL. Bind secrets to the destination as well
// as the composite primary key so replacing the endpoint invalidates the secret.
func (p ModelProvider) aad() []byte {
	return []byte("billing_model_providers\x00" + p.WorkspaceID + "\x00" + p.ProviderID + "\x00" + p.Endpoint)
}

func (s *Store) seal(p ModelProvider, secret []byte) (string, error) {
	if len(secret) == 0 || p.WorkspaceID == "" || p.ProviderID == "" || p.Endpoint == "" {
		return "", ErrInvalid
	}
	b, err := crypto.Encrypt(s.key, secret, p.aad())
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

func (s *Store) open(p ModelProvider, ref string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(ref)
	if err != nil {
		return nil, err
	}
	return crypto.Decrypt(s.key, b, p.aad())
}

func (s *Store) PutProvider(ctx context.Context, p ModelProvider, secret []byte) error {
	ref, err := s.seal(p, secret)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO billing_model_providers
 (workspace_id,provider_id,name,endpoint,credential_ref,enabled) VALUES ($1,$2,$3,$4,$5,$6)
 ON CONFLICT (workspace_id,provider_id) DO UPDATE SET name=excluded.name,
 endpoint=excluded.endpoint,credential_ref=excluded.credential_ref,enabled=excluded.enabled`,
		p.WorkspaceID, p.ProviderID, p.Name, p.Endpoint, ref, p.Enabled)
	return err
}

type ProviderModel struct {
	WorkspaceID, ProviderID, ModelID string
	InputRate, OutputRate, Currency  string // decimal rates in the specified currency
}

func (s *Store) PutModel(ctx context.Context, m ProviderModel) error {
	if !decimal.MatchString(m.InputRate) || !decimal.MatchString(m.OutputRate) || m.Currency == "" {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO billing_provider_models
 (workspace_id,provider_id,model_id,input_rate,output_rate,currency) VALUES ($1,$2,$3,$4::text::numeric,$5::text::numeric,$6)
 ON CONFLICT (workspace_id,provider_id,model_id) DO UPDATE SET input_rate=excluded.input_rate,
 output_rate=excluded.output_rate,currency=excluded.currency`,
		m.WorkspaceID, m.ProviderID, m.ModelID, m.InputRate, m.OutputRate, m.Currency)
	return err
}

type ModelRoute struct {
	WorkspaceID, ProjectID, RouteID, ProviderID, ModelID, Alias string
	Enabled                                                     bool
}

func (s *Store) PutRoute(ctx context.Context, r ModelRoute) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO billing_model_routes
 (workspace_id,project_id,route_id,provider_id,model_id,alias,enabled) VALUES ($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT (workspace_id,project_id,route_id) DO UPDATE SET provider_id=excluded.provider_id,
 model_id=excluded.model_id,alias=excluded.alias,enabled=excluded.enabled`,
		r.WorkspaceID, r.ProjectID, r.RouteID, r.ProviderID, r.ModelID, r.Alias, r.Enabled)
	return err
}

type Target struct {
	Provider   ModelProvider
	Model      ProviderModel
	Route      ModelRoute
	Credential []byte `json:"-"`
}

func (s *Store) Resolve(ctx context.Context, workspace, project, alias string) (Target, error) {
	var t Target
	var ref string
	p, m, r := &t.Provider, &t.Model, &t.Route
	err := s.pool.QueryRow(ctx, `SELECT r.route_id,r.provider_id,r.model_id,m.input_rate::text,m.output_rate::text,
 m.currency,p.name,p.endpoint,p.credential_ref FROM billing_model_routes r
 JOIN billing_provider_models m USING(workspace_id,provider_id,model_id)
 JOIN billing_model_providers p USING(workspace_id,provider_id)
 WHERE r.workspace_id=$1 AND r.project_id=$2 AND r.alias=$3 AND p.enabled AND r.enabled`,
		workspace, project, alias).Scan(&r.RouteID, &r.ProviderID, &r.ModelID, &m.InputRate, &m.OutputRate, &m.Currency, &p.Name, &p.Endpoint, &ref)
	if err != nil {
		return Target{}, err
	}
	r.WorkspaceID, r.ProjectID, r.Alias, r.Enabled = workspace, project, alias, true
	m.WorkspaceID, m.ProviderID, m.ModelID = workspace, r.ProviderID, r.ModelID
	p.WorkspaceID, p.ProviderID, p.Enabled = workspace, r.ProviderID, true
	t.Credential, err = s.open(*p, ref)
	if err != nil {
		return Target{}, err
	}
	return t, nil
}
