package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
)

const (
	primaryModelRoute = modelmeter.PrimaryRoute
	maxRateMicros     = 100_000_000_000
)

type modelPrice struct {
	Version       int64     `json:"version"`
	EffectiveAt   time.Time `json:"effective_at"`
	Currency      string    `json:"currency"`
	InputRate     int64     `json:"input_micros_per_token,string"`
	OutputRate    int64     `json:"output_micros_per_token,string"`
	BindingDigest string    `json:"binding_sha256,omitempty"`
	modelmeter.Limits
}

// Supported limits and rates bound the sum to 2e18. Settlement checks the
// measured tokens against those same limits before calculating the estimate.
func (p modelPrice) cost(input, output int64) int64 {
	return input*p.InputRate + output*p.OutputRate
}

const modelPriceFields = `version,effective_at,currency,input_micros_per_token,output_micros_per_token,
	binding_sha256,input_token_limit,output_token_limit,output_limit_field`

func scanModelPrice(row scanner) (*modelPrice, error) {
	var p modelPrice
	err := row.Scan(&p.Version, &p.EffectiveAt, &p.Currency, &p.InputRate, &p.OutputRate,
		&p.BindingDigest, &p.InputTokens, &p.OutputTokens, &p.OutputField)
	asUTC(&p.EffectiveAt)
	return &p, err
}

func (op *operation) modelPrice(providerID, modelID string, version int64, route, routeKey string) (*modelPrice, error) {
	p, err := scanModelPrice(op.row(`SELECT `+modelPriceFields+` FROM gateway_model_prices
		WHERE provider_id=$1 AND model_id=$2 AND model_version=$3 AND model_route=$4 AND route_key=$5 AND effective_at<=$6
		ORDER BY effective_at DESC LIMIT 1`, providerID, modelID, version, route, routeKey, op.now))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

func createModelPrice(op *operation) (reply, error) {
	if err := op.authorizeScope(workbenchModelPriceWrite, "", ""); err != nil {
		return reply{}, err
	}
	providerID := op.request.PathValue("provider_id")
	model := op.request.PathValue("model_id")
	if !(ProviderModelRef{ProviderID: providerID, ModelID: model}).valid() {
		return reply{}, errNotFound
	}
	var body struct {
		ModelVersion  int64     `json:"model_version"`
		Route         string    `json:"model_route"`
		RouteKey      string    `json:"route_key,omitempty"`
		Version       int64     `json:"version"`
		EffectiveAt   time.Time `json:"effective_at"`
		Currency      string    `json:"currency"`
		InputRate     *int64    `json:"input_micros_per_token,string"`
		OutputRate    *int64    `json:"output_micros_per_token,string"`
		BindingDigest string    `json:"binding_sha256,omitempty"`
		modelmeter.Limits
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Version < 1 || body.EffectiveAt.IsZero() || body.ModelVersion < 1 || !agentCurrency.MatchString(body.Currency) ||
		!body.Limits.Valid() || body.InputRate == nil || *body.InputRate < 0 || *body.InputRate > maxRateMicros ||
		body.OutputRate == nil || *body.OutputRate < 0 || *body.OutputRate > maxRateMicros {
		return reply{}, invalid("Invalid model price, effective time or token limits")
	}
	routeKey := body.RouteKey
	if routeKey == "" {
		routeKey = primaryModelRoute
	}
	if !validID(routeKey) {
		return reply{}, invalid("Invalid model price route key")
	}
	p := modelPrice{Version: body.Version, EffectiveAt: body.EffectiveAt, Currency: body.Currency,
		InputRate: *body.InputRate, OutputRate: *body.OutputRate, BindingDigest: body.BindingDigest, Limits: body.Limits}
	switch body.Route {
	case routeGateway:
		if p.BindingDigest != "" {
			return reply{}, invalid("Gateway model prices use the configured model version")
		}
	case routeNodeDirect:
		if !modelDigest.MatchString(p.BindingDigest) {
			return reply{}, invalid("Direct model prices require a binding_sha256")
		}
	default:
		return reply{}, invalid("Invalid managed model route")
	}
	var current, routeEnabled bool
	var fallback []byte
	err := op.row(`SELECT version=$3,$4=ANY(routes),`+currentModelFallback+` FROM gateway_provider_models
		WHERE provider_id=$1 AND model_id=$2`,
		providerID, model, body.ModelVersion, body.Route).Scan(&current, &routeEnabled, &fallback)
	if err != nil {
		return reply{}, missing(err)
	}
	if !current || !routeEnabled {
		return reply{}, errVersion
	}
	var policy *modelFallback
	if fallback != nil {
		if err := json.Unmarshal(fallback, &policy); err != nil {
			return reply{}, err
		}
	}
	if routeKey != primaryModelRoute {
		target := policy.target(body.Route, routeKey)
		if target == nil || target.BindingDigest != p.BindingDigest {
			return reply{}, invalid("Price requires the approved route binding")
		}
	} else if body.Route == routeNodeDirect && policy != nil && policy.DirectPrimaryBinding != "" &&
		policy.DirectPrimaryBinding != p.BindingDigest {
		return reply{}, invalid("Price requires the approved primary binding")
	}
	p.EffectiveAt = p.EffectiveAt.UTC().Truncate(time.Microsecond)
	result, err := op.exec(`INSERT INTO gateway_model_prices (provider_id,model_id,model_version,model_route,route_key,`+
		modelPriceFields+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT DO NOTHING`,
		providerID, model, body.ModelVersion, body.Route, routeKey, p.Version, p.EffectiveAt,
		p.Currency, p.InputRate, p.OutputRate, p.BindingDigest, p.InputTokens, p.OutputTokens, p.OutputField)
	if err != nil {
		return reply{}, err
	}
	created, err := result.RowsAffected()
	if err != nil {
		return reply{}, err
	}
	if created == 0 {
		prior, err := scanModelPrice(op.row(`SELECT `+modelPriceFields+` FROM gateway_model_prices
			WHERE provider_id=$1 AND model_id=$2 AND model_version=$3 AND model_route=$4 AND route_key=$5 AND version=$6`,
			providerID, model, body.ModelVersion, body.Route, routeKey, p.Version))
		if errors.Is(err, sql.ErrNoRows) || err == nil && (*prior != p) {
			return reply{}, errConflict
		}
		if err != nil {
			return reply{}, err
		}
	}
	op.event.ResourceID, op.event.ModelRoute = providerID+"/"+model, body.Route
	body.EffectiveAt = p.EffectiveAt
	return respond(http.StatusOK, body), nil
}

type costBudget struct {
	Version int64  `json:"version"`
	Period  string `json:"period"`
	Mode    string `json:"mode"`
	Warning int64  `json:"warning_micros,string"`
	Limit   int64  `json:"limit_micros,string"`
}

func (b costBudget) window(at time.Time) (time.Time, time.Time) {
	at = at.UTC()
	if b.Period == "day" {
		start := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 0, 1)
	}
	start := time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(0, 1, 0)
}

type budgetWrite struct {
	Expected *int64 `json:"expected_version"`
	Period   string `json:"period"`
	Mode     string `json:"mode"`
	Warning  *int64 `json:"warning_micros,string"`
	Limit    *int64 `json:"limit_micros,string"`
}

func (body budgetWrite) validate(currency string) error {
	if body.Expected == nil || *body.Expected < 0 {
		return invalid("Expected a non-negative budget version")
	}
	if !agentCurrency.MatchString(currency) || (body.Period != "day" && body.Period != "month") ||
		(body.Mode != "shadow" && body.Mode != "hard") || body.Warning == nil || body.Limit == nil ||
		*body.Warning < 0 || *body.Limit < *body.Warning {
		return invalid("Invalid currency, budget period, mode or thresholds")
	}
	return nil
}

func putCostBudget(op *operation) (reply, error) {
	project, err := op.pathProject(workbenchBudgetWrite)
	if err != nil {
		return reply{}, err
	}
	if err := project.checkWritable(); err != nil {
		return reply{}, err
	}
	currency := op.request.PathValue("currency")
	var body budgetWrite
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if err := body.validate(currency); err != nil {
		return reply{}, err
	}
	b, err := op.saveCostBudget(project, currency, body)
	return respond(http.StatusOK, b), err
}

func (op *operation) saveCostBudget(project Project, currency string, body budgetWrite) (costBudget, error) {
	b := costBudget{Period: body.Period, Mode: body.Mode, Warning: *body.Warning, Limit: *body.Limit}
	args := []any{project.WorkspaceID, project.ID, currency, b.Period, b.Mode, b.Warning, b.Limit}
	query := `INSERT INTO gateway_cost_budgets (workspace_id,project_id,currency,period,mode,warning_micros,limit_micros)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (workspace_id,project_id,currency) DO NOTHING RETURNING version`
	if *body.Expected != 0 {
		query = `UPDATE gateway_cost_budgets SET period=$4,mode=$5,warning_micros=$6,limit_micros=$7,version=version+1
			WHERE workspace_id=$1 AND project_id=$2 AND currency=$3 AND version=$8 RETURNING version`
		args = append(args, *body.Expected)
	}
	err := op.row(query, args...).Scan(&b.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return b, errVersion
	}
	if err != nil {
		return b, err
	}
	op.event.Revision, op.event.ResourceID = b.Version, currency
	_, err = op.exec(`SELECT gateway_observe_cost_budget($1,$2,$3,$4,$4)`, project.WorkspaceID, project.ID, currency, op.now)
	return b, err
}

func (op *operation) hasHardCostBudget(workspaceID, projectID string) (bool, error) {
	var hard bool
	err := op.row(`SELECT EXISTS (SELECT 1 FROM gateway_cost_budgets WHERE workspace_id=$1 AND project_id=$2 AND mode='hard')`,
		workspaceID, projectID).Scan(&hard)
	return hard, err
}

func (op *operation) costBudgetFor(workspaceID, projectID, currency string) (costBudget, error) {
	var b costBudget
	err := op.row(`SELECT version,period,mode,warning_micros,limit_micros FROM gateway_cost_budgets
		WHERE workspace_id=$1 AND project_id=$2 AND currency=$3`,
		workspaceID, projectID, currency).Scan(&b.Version, &b.Period, &b.Mode, &b.Warning, &b.Limit)
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	}
	return b, err
}

// amount is the additional reservation. Exposures use numeric aggregation
// because shadow-mode totals are not bounded by any admission limit.
func (op *operation) checkCostCapacity(workspaceID, projectID, currency string, b costBudget, at time.Time, amount int64) error {
	if b.Mode != "hard" {
		return nil
	}
	start, end := b.window(at)
	var fits bool
	err := op.row(`SELECT COALESCE(sum(estimated_micros+held_micros),0)+$6::numeric <= $7::numeric
		FROM gateway_cost_budget_exposure WHERE workspace_id=$1 AND project_id=$2 AND currency=$3
		AND reserved_at >= $4 AND reserved_at < $5`,
		workspaceID, projectID, currency, start, end, amount, b.Limit).Scan(&fits)
	if err == nil && !fits {
		return errCostBudget
	}
	return err
}

func (op *operation) costPriceUsable(workspaceID, projectID, providerID, modelID string, version int64,
	route, routeKey string, price *modelPrice, hard bool) (costBudget, error) {
	if price == nil {
		if hard {
			return costBudget{}, errCostRoute
		}
		return costBudget{}, nil
	}
	b, err := op.costBudgetFor(workspaceID, projectID, price.Currency)
	if err != nil || !hard {
		return b, err
	}
	if b.Mode == "" {
		return b, errCostRoute
	}
	var violation bool
	err = op.row(`SELECT EXISTS (SELECT 1 FROM gateway_model_ledger WHERE provider_id=$1 AND model_id=$2 AND model_version=$3
		AND model_route=$4 AND route_key=$5 AND reason_code IN ('usage_out_of_bounds','usage_invalid'))
		OR ($4='gateway' AND $5='primary' AND EXISTS (SELECT 1 FROM gateway_rudy_sandbox_runs r
			JOIN gateway_rudy_sandbox_calls c ON c.run_id=r.id WHERE r.workspace_id=$6 AND r.project_id=$7
			AND r.definition #>> '{model,provider_id}'=$1 AND r.model_id=$2 AND r.model_version=$3
			AND c.reason_code IN ('usage_out_of_bounds','usage_invalid')))`,
		providerID, modelID, version, route, routeKey, workspaceID, projectID).Scan(&violation)
	if err == nil && violation {
		return b, errCostRoute
	}
	return b, err
}

func (op *operation) costRouteEligible(workspaceID, projectID, providerID, modelID string, version int64, node Node, hard bool) (bool, error) {
	if node.ModelRoute == routeNodeDirect && !node.modelAccounting {
		return false, nil
	}
	if !hard {
		return true, nil
	}
	if node.ModelRoute == routeExternal {
		return false, nil
	}
	if modelID == "" {
		return true, nil
	}
	price, err := op.modelPrice(providerID, modelID, version, node.ModelRoute, primaryModelRoute)
	if err != nil {
		return false, err
	}
	_, err = op.costPriceUsable(workspaceID, projectID, providerID, modelID, version, node.ModelRoute, primaryModelRoute, price, hard)
	if err == errCostRoute {
		return false, nil
	}
	return err == nil, err
}
