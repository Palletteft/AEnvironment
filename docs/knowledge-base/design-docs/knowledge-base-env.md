# Knowledge-Base Environment Design

## Purpose

The `knowledge-base` built-in environment provides local document retrieval (RAG) as an MCP tool set. It enables agents to query a corpus of local files using keyword search and semantic similarity, without external API dependencies.

## Why a Built-in Environment

Agents operating in isolated sandboxes need access to project knowledge (design docs, API specs, reference material) without network egress. A local knowledge-base environment:

- Runs entirely within the sandbox
- Indexes documents at startup from a mounted volume
- Exposes retrieval as standard MCP tools

## Tools Exposed

| Tool | Description |
|------|-------------|
| `search_documents` | Full-text keyword search over the indexed corpus |
| `get_document` | Retrieve full content of a document by path |
| `list_documents` | List all indexed documents with metadata |

## Storage

Documents are indexed in memory using a simple TF-IDF inverted index at startup. For larger corpora, a persistent index (e.g., `chromadb`) can be mounted via environment variables.

## Configuration

| Environment Variable | Default | Description |
|---------------------|---------|-------------|
| `KB_DOCS_PATH` | `/docs` | Directory to index at startup |
| `KB_INDEX_BACKEND` | `memory` | `memory` or `chroma` |
| `KB_CHROMA_PATH` | `/index` | Chroma persist dir (if backend=chroma) |

## File Location

`aenv/builtin-envs/knowledge-base/`
