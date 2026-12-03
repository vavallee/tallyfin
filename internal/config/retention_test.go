package config_test

import (
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/config"
)

func TestLoad_Retention(t *testing.T) {
	env := validEnv(t)
	cfg, err := config.Load(lookup(env))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.StoreAddresses || cfg.AddressRetentionDays != 90 || cfg.RawRetentionDays != 30 ||
		cfg.AuditRetentionDays != 365 || cfg.HistoryRetentionDays != 0 {
		t.Errorf("defaults = %+v", cfg)
	}

	env["TALLYFIN_STORE_ADDRESSES"] = "false"
	env["TALLYFIN_ADDRESS_RETENTION_DAYS"] = "7"
	env["TALLYFIN_RAW_PAYLOAD_RETENTION_DAYS"] = "1"
	env["TALLYFIN_AUDIT_RETENTION_DAYS"] = "30"
	env["TALLYFIN_HISTORY_RETENTION_DAYS"] = "400"
	cfg, err = config.Load(lookup(env))
	if err != nil || cfg.StoreAddresses || cfg.AddressRetentionDays != 7 || cfg.RawRetentionDays != 1 ||
		cfg.AuditRetentionDays != 30 || cfg.HistoryRetentionDays != 400 {
		t.Errorf("set = %+v, %v", cfg, err)
	}
}

func TestLoad_RetentionRefusesBadValues(t *testing.T) {
	for name, value := range map[string]string{
		"TALLYFIN_STORE_ADDRESSES": "perhaps", "TALLYFIN_ADDRESS_RETENTION_DAYS": "6",
		"TALLYFIN_RAW_PAYLOAD_RETENTION_DAYS": "0", "TALLYFIN_AUDIT_RETENTION_DAYS": "29",
		"TALLYFIN_HISTORY_RETENTION_DAYS": "-1",
	} {
		bad := validEnv(t)
		bad[name] = value
		if _, err := config.Load(lookup(bad)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: %v", name, value, err)
		}
	}
}
