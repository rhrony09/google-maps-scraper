# Google Maps Scraper — Remote MCP Integration Guide

This guide explains how to connect **Google Maps Scraper** (`https://scraper.optixyn.com`) to any AI assistant or coding agent (**Cursor, OpenCode, Claude Code, Claude Desktop, VS Code**) **directly online using just your Endpoint URL + API Key** — without sharing your local project folder, zipping files, or running heavy browsers locally.

---

## Architecture: Native Online Remote MCP (`/mcp`)

The scraper server includes a built-in **Streamable HTTP MCP endpoint** at `/mcp`, protected by your existing `API_KEY` (`X-API-Key` or `Authorization: Bearer`):

```
+------------------------------------------+
| AI Client (Cursor / OpenCode / Claude)   |
+------------------------------------------+
                    |
                    |  HTTPS POST /mcp (JSON-RPC 2.0)
                    |  Header: X-API-Key: <API_KEY>
                    v
+------------------------------------------+
| VPS Docker Server: scraper.optixyn.com   |
|  - Built-in /mcp endpoint (Go)           |
|  - Headless Chromium + SQLite + Webhook  |
+------------------------------------------+
```

### One-Time VPS Deployment (To Enable `/mcp` Online)

Push your updated repository to your VPS and rebuild the Docker container once:

```bash
git pull origin main
docker compose up --build -d
```

Once rebuilt, `https://scraper.optixyn.com/mcp` is permanently online and ready for any team member or AI client.

---

## Method 1 (Recommended): Connect Directly Online (Zero Local Files)

Only your **Endpoint URL** (`https://scraper.optixyn.com/mcp`) and **API Key** are required. No local scripts, no cloning, no zip files.

### 1. Cursor IDE (`.cursor/mcp.json` or Global MCP Settings)

```json
{
  "mcpServers": {
    "google-maps-scraper": {
      "type": "http",
      "url": "https://scraper.optixyn.com/mcp",
      "headers": {
        "X-API-Key": "e2c416194b9d05bcc5f2c3a6a7d3a034"
      }
    }
  }
}
```

### 2. OpenCode (`opencode.json`)

```json
{
  "mcp": {
    "google-maps-scraper": {
      "type": "remote",
      "url": "https://scraper.optixyn.com/mcp",
      "headers": {
        "X-API-Key": "e2c416194b9d05bcc5f2c3a6a7d3a034"
      },
      "enabled": true
    }
  }
}
```

### 3. Claude Code (CLI)

Run one command in any terminal:

```bash
claude mcp add --transport http google-maps-scraper https://scraper.optixyn.com/mcp --header "X-API-Key: e2c416194b9d05bcc5f2c3a6a7d3a034"
```

### 4. VS Code (`.vscode/mcp.json` / Copilot / Cline / Roo Code)

```json
{
  "servers": {
    "google-maps-scraper": {
      "type": "http",
      "url": "https://scraper.optixyn.com/mcp",
      "headers": {
        "X-API-Key": "e2c416194b9d05bcc5f2c3a6a7d3a034"
      }
    }
  }
}
```

### 5. Claude Desktop (Local Config via `mcp-remote`, Zero Project Files)

If your Claude Desktop plan only accepts `command`/`args` in `claude_desktop_config.json`, use the official `mcp-remote` package over `npx` — still zero local project files needed:

- **Windows:** `%APPDATA%\Claude\claude_desktop_config.json`
- **macOS:** `~/Library/Application Support/Claude/claude_desktop_config.json`

```json
{
  "mcpServers": {
    "google-maps-scraper": {
      "command": "npx",
      "args": [
        "-y",
        "mcp-remote",
        "https://scraper.optixyn.com/mcp",
        "--header",
        "X-API-Key: e2c416194b9d05bcc5f2c3a6a7d3a034"
      ]
    }
  }
}
```

---

## Method 2 (Portable Fallback): Single Zero-Dependency Script

If you want to connect to your live VPS REST API **before rebuilding Docker on the VPS**, or want to share **one standalone file** with a teammate (requires Node.js 18+, **zero `npm install` / zero `node_modules`**):

1. Share only the single file [`mcp/index.js`](../mcp/index.js) (e.g., save it anywhere like `C:\tools\gmaps-mcp.js`).
2. Point any stdio MCP client to that single file with your URL & API Key:

```json
{
  "mcpServers": {
    "google-maps-scraper": {
      "command": "node",
      "args": ["C:/tools/gmaps-mcp.js"],
      "env": {
        "SCRAPER_API_URL": "https://scraper.optixyn.com",
        "SCRAPER_API_KEY": "e2c416194b9d05bcc5f2c3a6a7d3a034"
      }
    }
  }
}
```

---

## Available MCP Tools

1. `scrape_google_maps`: Start a scraping job (`query`, `depth`, `lang`, `email`, `fast_mode`, `lat`, `lon`, `max_time_seconds`, `webhook_url`, `wait_for_results`).
2. `get_scrape_status`: Check job status (`pending`, `working`, `ok`, `failed`).
3. `get_scrape_results`: Fetch extracted leads as structured JSON (`job_id`, `limit`, `offset`, `format`: `"summary"` | `"full"`).
4. `list_recent_jobs`: List recent scraping jobs on the server.

---

## Quick Verification (`curl`)

Test the live `/mcp` endpoint after rebuilding your VPS container:

```bash
curl -X POST https://scraper.optixyn.com/mcp \
  -H "Content-Type: application/json" \
  -H "X-API-Key: e2c416194b9d05bcc5f2c3a6a7d3a034" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```
