package config

import "testing"

type mockConfigProvider struct {
	values map[string]string
}

func (m *mockConfigProvider) Get(key string) (string, bool) {
	v, ok := m.values[key]
	return v, ok
}

func (m *mockConfigProvider) OnChange(_ string, _ CallbackFunc) {}

func (m *mockConfigProvider) GetClient() (instance interface{}) { return nil }

func TestConfigStoreInitLoadsDatabaseKeyOutsideLive(t *testing.T) {
	t.Setenv("env", "test")
	cs := NewConfigStore(&mockConfigProvider{
		values: map[string]string{
			"database":       `{"host":"db.test","port":3306,"database":"envhub_test","username":"user","password":"pass"}`,
			"admin_database": `{"host":"db.live","port":3306,"database":"envhub_live","username":"user","password":"pass"}`,
		},
	})

	var cfg ApplicationConfig
	cs.Init(&cfg)

	if cfg.DBConfig == nil {
		t.Fatal("DBConfig should be loaded from database")
	}
	if cfg.DBConfig.Host != "db.test" {
		t.Fatalf("unexpected DB host: %s", cfg.DBConfig.Host)
	}
	if cfg.DBConfig.Database != "envhub_test" {
		t.Fatalf("unexpected database name: %s", cfg.DBConfig.Database)
	}
}

func TestConfigStoreInitLoadsAdminDatabaseKeyInLive(t *testing.T) {
	t.Setenv("env", "live")
	cs := NewConfigStore(&mockConfigProvider{
		values: map[string]string{
			"database":       `{"host":"db.test","port":3306,"database":"envhub_test","username":"user","password":"pass"}`,
			"admin_database": `{"host":"db.example","port":3306,"database":"envhub","username":"user","password":"pass"}`,
		},
	})

	var cfg ApplicationConfig
	cs.Init(&cfg)

	if cfg.DBConfig == nil {
		t.Fatal("DBConfig should be loaded from admin_database")
	}
	if cfg.DBConfig.Host != "db.example" {
		t.Fatalf("unexpected DB host: %s", cfg.DBConfig.Host)
	}
	if cfg.DBConfig.Database != "envhub" {
		t.Fatalf("unexpected database name: %s", cfg.DBConfig.Database)
	}
}

func TestConfigStoreInitLoadsAEnvConfig(t *testing.T) {
	t.Setenv("env", "test")
	cs := NewConfigStore(&mockConfigProvider{
		values: map[string]string{
			"database":    `{"host":"db.test","port":3306,"database":"envhub_test","username":"user","password":"pass"}`,
			"aenv_config": `{"service_api_key":"service-secret","admin_api_key":"admin-secret"}`,
		},
	})

	var cfg ApplicationConfig
	cs.Init(&cfg)

	if cfg.AEnvConfig.ServiceAPIKey != "service-secret" {
		t.Fatalf("unexpected service api key: %q", cfg.AEnvConfig.ServiceAPIKey)
	}
	if cfg.AEnvConfig.AdminAPIKey != "admin-secret" {
		t.Fatalf("unexpected admin api key: %q", cfg.AEnvConfig.AdminAPIKey)
	}
}
