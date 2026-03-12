# Knowledge-Base Retrieval Environment

- **Status**: Active
- **Owner**: platform
- **Created**: 2026-03-12

## Problem

Agents running in isolated sandboxes have no access to project documentation, design decisions, or reference material. They cannot query Slack, wikis, or external systems. This limits their ability to reason about the codebase without re-discovering context from source files.

## Solution

A built-in `knowledge-base` environment that:
1. Mounts a local docs directory at container startup
2. Indexes all text files (`.md`, `.txt`, `.py`, `.go`) in memory
3. Exposes three MCP tools: `search_documents`, `get_document`, `list_documents`

Agents use this environment to retrieve relevant design docs, API specs, and reference material during task execution.

## Acceptance Criteria

- [ ] `search_documents(query)` returns ranked list of matching document snippets
- [ ] `get_document(path)` returns the full content of a file by relative path
- [ ] `list_documents()` returns all indexed paths with last-modified timestamps
- [ ] Indexes within 5 seconds for a corpus of 500 files
- [ ] Runs without network access
- [ ] Passes `pytest` in `aenv/builtin-envs/knowledge-base/test/`

## Out of Scope

- Semantic (embedding-based) search — tracked as DEBT-005
- Write operations (document creation/modification)
- Multi-corpus federation
