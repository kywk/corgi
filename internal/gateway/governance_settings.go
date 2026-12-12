package gateway

import (
	"encoding/json"
	"time"
)

type GovernanceSettings struct {
	NonProdMaxDays             int `json:"non_prod_max_days"`
	RotationOverlapDefaultDays int `json:"rotation_overlap_default_days"`
	RotationOverlapMaxDays     int `json:"rotation_overlap_max_days"`
	RequestTTLDays             int `json:"request_ttl_days"`
	HandoverSuspendDays        int `json:"handover_suspend_days"`
	HandoverRevokeDays         int `json:"handover_revoke_days"`
	ReviewProdDays             int `json:"review_prod_days"`
	ReviewNonProdDays          int `json:"review_non_prod_days"`
	ReviewGraceDays            int `json:"review_grace_days"`
	IdleProdNotifyDays         int `json:"idle_prod_notify_days"`
	IdleProdSuspendDays        int `json:"idle_prod_suspend_days"`
	IdleNonProdNotifyDays      int `json:"idle_non_prod_notify_days"`
	IdleNonProdSuspendDays     int `json:"idle_non_prod_suspend_days"`
}

func (g *Gateway) governanceSettingsRoutes() {
	g.route("GET /v1/admin/governance-settings", gateSession, "", getGovernanceSettings)
	g.route("PUT /v1/admin/governance-settings", workbenchGovernanceSettingsWrite, workbenchGovernanceSettingsWrite, putGovernanceSettings)
}

// loadGovernanceSettings reads the current policy within the caller's transaction.
func (op *operation) loadGovernanceSettings() (GovernanceSettings, error) {
	var settings GovernanceSettings
	var raw []byte
	if err := op.row(`SELECT settings FROM gateway_governance_settings WHERE singleton`).Scan(&raw); err != nil {
		return settings, err
	}
	err := json.Unmarshal(raw, &settings)
	return settings, err
}

func (op *operation) authorizeGovernanceSettings(action string) error {
	_, err := op.decide(Gate(action), Scope{})
	if err == errNotFound {
		// This route has a single platform-wide scope.
		return errForbidden
	}
	return err
}

func getGovernanceSettings(op *operation) (reply, error) {
	if err := op.authorizeGovernanceSettings(workbenchSettingsRead); err != nil {
		return reply{}, err
	}
	settings, err := op.loadGovernanceSettings()
	return respond(200, settings), err
}

type governanceSettingsUpdate struct {
	Expected GovernanceSettings `json:"expected"`
	Settings GovernanceSettings `json:"settings"`
}

func putGovernanceSettings(op *operation) (reply, error) {
	if err := op.authorizeGovernanceSettings(workbenchGovernanceSettingsWrite); err != nil {
		return reply{}, err
	}
	var update governanceSettingsUpdate
	if err := decode(op.request, &update, false); err != nil {
		return reply{}, err
	}
	if err := update.Expected.validate(); err != nil {
		return reply{}, err
	}
	if err := update.Settings.validate(); err != nil {
		return reply{}, err
	}
	expected, err := json.Marshal(update.Expected)
	if err != nil {
		return reply{}, err
	}
	raw, err := json.Marshal(update.Settings)
	if err != nil {
		return reply{}, err
	}
	result, err := op.exec(`UPDATE gateway_governance_settings SET settings=$1 WHERE singleton AND settings=$2::jsonb`, string(raw), string(expected))
	if err != nil {
		return reply{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return reply{}, err
	}
	if count == 0 {
		return reply{}, errVersion
	}
	op.event.ReasonCode = "settings_updated"
	return respond(200, update.Settings), nil
}

func (settings GovernanceSettings) validate() error {
	for _, days := range [...]int{
		settings.NonProdMaxDays, settings.RotationOverlapDefaultDays, settings.RotationOverlapMaxDays,
		settings.RequestTTLDays, settings.HandoverSuspendDays, settings.HandoverRevokeDays,
		settings.ReviewProdDays, settings.ReviewNonProdDays, settings.ReviewGraceDays,
		settings.IdleProdNotifyDays, settings.IdleProdSuspendDays, settings.IdleNonProdNotifyDays, settings.IdleNonProdSuspendDays,
	} {
		if days < 1 {
			return invalid("Governance day settings must be positive integers")
		}
	}
	if settings.RotationOverlapDefaultDays > settings.RotationOverlapMaxDays {
		return invalid("The default rotation overlap exceeds the maximum")
	}
	return nil
}

func governanceDeadline(now time.Time, days int) (time.Time, error) {
	// Keep calculated timestamps within the RFC 3339 year range.
	if days > (10000-now.Year())*366 {
		return time.Time{}, invalid("The configured number of days exceeds the supported timestamp range")
	}
	deadline := now.AddDate(0, 0, days)
	if deadline.Year() > 9999 {
		return time.Time{}, invalid("The configured number of days exceeds the supported timestamp range")
	}
	return deadline, nil
}
