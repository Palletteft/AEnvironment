package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"log"
	"os"
	"time"

	sdk "git.garena.com/shopee/platform/config-sdk-go"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

const (
	configGroup     = "compass_llm"
	configProject   = "llmadminplt"
	configNamespace = "compass_llm_test_default"
	configSecret    = "a020a1f66c69110d1a62a6a5c4d7cf6a736c909e172c23d0ed6e324f17963c7a"
)

type DatabaseConfig struct {
	Port      int    `json:"port"`
	SlavePort int    `json:"be_slave_port"`
	Database  string `json:"database"`
	Password  string `json:"password"`
	Username  string `json:"username"`
	Host      string `json:"host"`
	SlaveHost string `json:"be_slave_host"`
	Charset   string `json:"charset"`
}

var migrations = []struct {
	name string
	sql  string
}{
	{
		name: "add backend column to env_environment",
		sql: `ALTER TABLE env_environment
			ADD COLUMN backend VARCHAR(32) NOT NULL DEFAULT 'sandbox'
			COMMENT '后端容器类型: sandbox / k8s / standard / faas / local'
			AFTER deploy_type`,
	},
	{
		name: "drop deploy_type column from env_environment",
		sql:  `ALTER TABLE env_environment DROP COLUMN deploy_type`,
	},
	{
		name: "drop test_config column from env_environment",
		sql:  `ALTER TABLE env_environment DROP COLUMN test_config`,
	},
}

func main() {
	env := "test"
	if len(os.Args) > 1 {
		env = os.Args[1]
	}

	ns, secret := configNamespace, configSecret
	switch env {
	case "test":
		ns = "compass_llm_test_default"
		secret = "a020a1f66c69110d1a62a6a5c4d7cf6a736c909e172c23d0ed6e324f17963c7a"
	case "live":
		ns = "compass_llm_live_default"
		secret = "3752652bb4688b688c27f261c4b9526fb1f74233d4e71d42c0a71a5ac867dffb"
	case "liveish":
		ns = "compass_llm_liveish_default"
		secret = "3752652bb4688b688c27f261c4b9526fb1f74233d4e71d42c0a71a5ac867dffb"
	default:
		log.Fatalf("unknown env: %s (supported: test, live, liveish)", env)
	}

	log.Printf("=== AEnv Database Migration ===")
	log.Printf("environment: %s, namespace: %s", env, ns)

	configKey := "database"
	if env == "live" {
		configKey = "admin_database"
	}

	dbCfg := loadDBConfig(ns, secret, configKey)
	log.Printf("database: %s@%s:%d/%s", dbCfg.Username, dbCfg.Host, dbCfg.Port, dbCfg.Database)

	db := connectDB(dbCfg)

	for i, m := range migrations {
		log.Printf("[%d/%d] running: %s", i+1, len(migrations), m.name)
		if err := db.Exec(m.sql).Error; err != nil {
			if isAlreadyAppliedError(err) {
				log.Printf("[%d/%d] skipped (already applied)", i+1, len(migrations))
			} else {
				log.Fatalf("[%d/%d] FAILED: %v", i+1, len(migrations), err)
			}
		} else {
			log.Printf("[%d/%d] OK", i+1, len(migrations))
		}
	}

	log.Printf("=== Migration complete ===")
}

func loadDBConfig(namespace, secret, configKey string) *DatabaseConfig {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := sdk.Connect(ctx)
	if err != nil {
		log.Fatalf("failed to connect config center: %v", err)
	}

	ns, _, err := client.Subscribe(
		sdk.NewNamespaceIdentity(configGroup, configProject, namespace),
		sdk.WithNamespaceSecret(secret),
	)
	if err != nil {
		log.Fatalf("failed to subscribe namespace: %v", err)
	}

	r := ns.GetAsReader(configKey)
	if r == nil {
		log.Fatalf("config key '%s' not found in namespace %s", configKey, namespace)
	}
	bs, err := ioutil.ReadAll(r)
	if err != nil {
		log.Fatalf("failed to read '%s' config: %v", configKey, err)
	}

	var cfg DatabaseConfig
	if err := json.Unmarshal(bs, &cfg); err != nil {
		log.Fatalf("failed to parse database config: %v", err)
	}
	return &cfg
}

func connectDB(cfg *DatabaseConfig) *gorm.DB {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		cfg.Username, cfg.Password, cfg.Host, cfg.Port, cfg.Database)

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		log.Fatalf("failed to connect database: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("failed to get sql.DB: %v", err)
	}
	if err := sqlDB.Ping(); err != nil {
		log.Fatalf("failed to ping database: %v", err)
	}

	return db
}

// isAlreadyAppliedError returns true for MySQL errors that indicate
// the migration was already applied (idempotent):
//   - 1054: Unknown column (AFTER reference column already dropped by a later migration)
//   - 1060: Duplicate column name (ADD COLUMN already done)
//   - 1091: Can't DROP ... check that column/key exists (DROP already done)
func isAlreadyAppliedError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return contains(msg, "1054") || contains(msg, "Unknown column") ||
		contains(msg, "1060") || contains(msg, "Duplicate column name") ||
		contains(msg, "1091") || contains(msg, "check that column/key exists")
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchString(s, substr)
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
