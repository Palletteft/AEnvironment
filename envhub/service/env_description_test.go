/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
*/

package service

import (
	"testing"

	"envhub/models"
)

func TestEnvToEntity_EntityToEnv_DescriptionRoundTrip(t *testing.T) {
	env := models.NewEnv("myenv-1.0.0", "myenv", "template description from config.json", "1.0.0", "s3://bucket/code")
	entity, err := envToEntity("myenv-1.0.0", env, 1)
	if err != nil {
		t.Fatalf("envToEntity: %v", err)
	}
	if entity.Description == nil || *entity.Description != "template description from config.json" {
		t.Fatalf("entity.Description = %v", entity.Description)
	}

	back, err := entityToEnv(entity)
	if err != nil {
		t.Fatalf("entityToEnv: %v", err)
	}
	if back.Description != "template description from config.json" {
		t.Errorf("Description = %q", back.Description)
	}
}

func TestEnvToEntity_EntityToEnv_EmptyDescription(t *testing.T) {
	env := models.NewEnv("e-v", "e", "", "v", "")
	entity, err := envToEntity("e-v", env, 1)
	if err != nil {
		t.Fatal(err)
	}
	if entity.Description != nil {
		t.Errorf("expected nil description in entity, got %v", entity.Description)
	}
	back, err := entityToEnv(entity)
	if err != nil {
		t.Fatal(err)
	}
	if back.Description != "" {
		t.Errorf("Description = %q", back.Description)
	}
}
