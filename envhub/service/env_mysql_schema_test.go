package service

import (
	"strings"
	"testing"

	"envhub/dao"
)

func TestCurrentEnvTableSchemaUsesLegacyColumnsOutsideLive(t *testing.T) {
	t.Setenv("env", "test")

	schema := currentEnvTableSchema()
	if schema.Name != "name" || schema.Version != "version" || schema.Tools != "tools" {
		t.Fatalf("unexpected legacy schema: %+v", schema)
	}
}

func TestCurrentEnvTableSchemaUsesLiveColumnsInLive(t *testing.T) {
	t.Setenv("env", "live")

	schema := currentEnvTableSchema()
	if schema.Name != "env_name" || schema.Version != "env_version" || schema.Tools != "tool_defs" {
		t.Fatalf("unexpected live schema: %+v", schema)
	}
}

func TestLiveSchemaSelectAliasesMatchLegacyEntityFields(t *testing.T) {
	t.Setenv("env", "live")

	selectSQL := currentEnvTableSchema().selectEntityColumns()
	for _, expected := range []string{
		"env_name AS name",
		"env_version AS version",
		"backend_type AS backend",
		"env_owner AS owner",
		"env_desc AS description",
		"repo_url AS code_url",
		"tool_defs AS tools",
		"env_state AS status",
	} {
		if !strings.Contains(selectSQL, expected) {
			t.Fatalf("select columns missing alias %q: %s", expected, selectSQL)
		}
	}
}

func TestLiveSchemaCreateMapUsesLiveColumnNamesAndNonNullText(t *testing.T) {
	t.Setenv("env", "live")

	schema := currentEnvTableSchema()
	entity := &dao.EnvEnvironment{
		Name:            "demo",
		Version:         "1.0.0",
		Backend:         "sandbox",
		Owner:           "owner",
		Status:          "Init",
		ResourceVersion: 1,
	}

	values := schema.entityCreateMap(entity)
	if values["env_name"] != "demo" || values["env_version"] != "1.0.0" {
		t.Fatalf("unexpected key fields: %#v", values)
	}
	if values["env_desc"] != "" {
		t.Fatalf("live env_desc should be empty string when description is nil: %#v", values["env_desc"])
	}
	if values["repo_url"] != "" {
		t.Fatalf("live repo_url should be empty string when code_url is nil: %#v", values["repo_url"])
	}
	if _, exists := values["name"]; exists {
		t.Fatalf("live create map should not contain legacy column name: %#v", values)
	}
}
