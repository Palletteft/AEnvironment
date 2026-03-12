# API Schema (Generated)

This file is auto-generated. Do not edit manually.

Generated from: `envhub/` and `api-service/` OpenAPI specs.

Last generated: 2026-03-12

## EnvHub API

### `GET /env`
List all registered environments.

**Response**: `[{ "name": str, "version": str, "status": str, "tags": [str] }]`

### `POST /env`
Register a new environment.

**Body**: `{ "name": str, "version": str, "config": object }`

### `GET /env/:name/:version`
Get environment metadata.

### `DELETE /env/:name/:version`
Deregister an environment.

## API-Service API

### `POST /instance`
Create a new environment instance.

**Body**: `{ "env_name": str, "env_version": str, "environment_variables": object }`

**Response**: `{ "instance_id": str, "ip": str, "port": int, "status": str }`

### `GET /instance/:id`
Get instance status.

### `DELETE /instance/:id`
Release an instance.

### `POST /env/:name/:version/tools`
Trigger tools discovery for an environment.

### MCP Proxy

`POST /mcp/:instance_id/*` — forwards MCP requests to the sandbox.
