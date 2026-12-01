#!/usr/bin/env node
/**
 * Standalone, zero-dependency MCP (stdio) bridge for Google Maps Scraper REST API.
 * Can be copied as a single file anywhere (Node.js 18+ required, no npm install needed).
 */
import readline from "node:readline";

const API_BASE = (process.env.SCRAPER_API_URL || "https://scraper.optixyn.com").replace(/\/+$/, "");
const API_KEY = process.env.SCRAPER_API_KEY || "";

function parseCSV(csvText) {
  const rows = [];
  let currentRow = [];
  let currentField = "";
  let insideQuotes = false;

  for (let i = 0; i < csvText.length; i++) {
    const char = csvText[i];
    const nextChar = csvText[i + 1];

    if (char === '"') {
      if (insideQuotes && nextChar === '"') {
        currentField += '"';
        i++;
      } else {
        insideQuotes = !insideQuotes;
      }
    } else if (char === "," && !insideQuotes) {
      currentRow.push(currentField.trim());
      currentField = "";
    } else if ((char === "\r" || char === "\n") && !insideQuotes) {
      if (char === "\r" && nextChar === "\n") i++;
      currentRow.push(currentField.trim());
      if (currentRow.some((f) => f.length > 0)) rows.push(currentRow);
      currentRow = [];
      currentField = "";
    } else {
      currentField += char;
    }
  }

  if (currentField.length > 0 || currentRow.length > 0) {
    currentRow.push(currentField.trim());
    if (currentRow.some((f) => f.length > 0)) rows.push(currentRow);
  }

  if (rows.length === 0) return [];
  const headers = rows[0];
  return rows.slice(1).map((row) => {
    const record = {};
    for (let c = 0; c < headers.length; c++) {
      if (row[c]) record[headers[c]] = row[c];
    }
    return record;
  });
}

async function apiFetch(endpoint, options = {}) {
  const headers = {
    ...(API_KEY ? { "X-API-Key": API_KEY, Authorization: `Bearer ${API_KEY}` } : {}),
    ...(options.headers || {}),
  };
  return fetch(`${API_BASE}${endpoint}`, { ...options, headers });
}

const TOOLS = [
  {
    name: "scrape_google_maps",
    description:
      "Start a Google Maps scraping job on the remote scraper server (extracts names, phones, websites, public emails, ratings, addresses).",
    inputSchema: {
      type: "object",
      properties: {
        query: { type: "string", description: "Search query, e.g. 'Dentists in Berlin, Germany'" },
        depth: { type: "integer", description: "Scroll depth (1 page ≈ 20 listings, default 1)", default: 1 },
        lang: { type: "string", description: "Two-letter language code (default 'en')", default: "en" },
        email: { type: "boolean", description: "Visit websites to extract public emails (default true)", default: true },
        fast_mode: { type: "boolean", description: "Fast HTTP mode (requires lat and lon)", default: false },
        lat: { type: "string", description: "Latitude (required if fast_mode is true)" },
        lon: { type: "string", description: "Longitude (required if fast_mode is true)" },
        max_time_seconds: { type: "integer", description: "Max runtime in seconds (default 600)", default: 600 },
        wait_for_results: {
          type: "boolean",
          description: "If true, poll up to 45 seconds and return extracted leads directly",
          default: false,
        },
      },
      required: ["query"],
    },
  },
  {
    name: "get_scrape_status",
    description: "Check the status (pending, working, ok, failed) of a scraping job.",
    inputSchema: {
      type: "object",
      properties: { job_id: { type: "string", description: "Job UUID" } },
      required: ["job_id"],
    },
  },
  {
    name: "get_scrape_results",
    description: "Download and retrieve scraped leads from a completed job.",
    inputSchema: {
      type: "object",
      properties: {
        job_id: { type: "string", description: "Job UUID" },
        limit: { type: "integer", description: "Maximum leads to return (default 20)", default: 20 },
        format: { type: "string", enum: ["summary", "full"], default: "summary" },
      },
      required: ["job_id"],
    },
  },
  {
    name: "list_recent_jobs",
    description: "List recent scraping jobs on the server.",
    inputSchema: { type: "object", properties: {} },
  },
];

function summarizeRecord(r) {
  return {
    title: r.title || "",
    category: r.category || "",
    phone: r.phone || "",
    emails: r.emails || "",
    website: r.website || "",
    review_rating: r.review_rating || "",
    review_count: r.review_count || "",
    address: r.address || "",
    link: r.link || "",
  };
}

async function callTool(name, args = {}) {
  try {
    if (name === "scrape_google_maps") {
      const query = String(args.query || "").trim();
      if (!query) return { isError: true, content: [{ type: "text", text: "query is required" }] };

      const payload = {
        name: `MCP: ${query}`,
        keywords: [query],
        lang: args.lang || "en",
        zoom: 15,
        lat: args.lat || "",
        lon: args.lon || "",
        fast_mode: Boolean(args.fast_mode),
        radius: 10000,
        depth: Number(args.depth) > 0 ? Number(args.depth) : 1,
        email: args.email !== undefined ? Boolean(args.email) : true,
        max_time: Number(args.max_time_seconds) > 0 ? Number(args.max_time_seconds) : 600,
      };

      const res = await apiFetch("/api/v1/jobs", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });

      if (!res.ok) {
        return { isError: true, content: [{ type: "text", text: `Error (${res.status}): ${await res.text()}` }] };
      }

      const { id: jobId } = await res.json();
      if (!args.wait_for_results) {
        return {
          content: [{
            type: "text",
            text: `Scraping job started!\n- job_id: ${jobId}\n- query: "${query}"\n- status: pending\n\nUse get_scrape_status or get_scrape_results with job_id "${jobId}".`,
          }],
        };
      }

      const deadline = Date.now() + 45000;
      let status = "pending";
      while (Date.now() < deadline) {
        await new Promise((r) => setTimeout(r, 2000));
        const stRes = await apiFetch(`/api/v1/jobs/${jobId}`);
        if (stRes.ok) {
          const stData = await stRes.json();
          status = stData.Status || stData.status || "pending";
          if (status === "ok" || status === "failed") break;
        }
      }

      if (status !== "ok") {
        return {
          content: [{ type: "text", text: `Job ${jobId} is currently '${status}'. Call get_scrape_results shortly.` }],
        };
      }

      const dlRes = await apiFetch(`/api/v1/jobs/${jobId}/download`);
      if (!dlRes.ok) {
        return { isError: true, content: [{ type: "text", text: `Download error (${dlRes.status})` }] };
      }

      const records = parseCSV(await dlRes.text());
      return {
        content: [{
          type: "text",
          text: JSON.stringify(
            { job_id: jobId, total_rows: records.length, results: records.slice(0, 15).map(summarizeRecord) },
            null,
            2
          ),
        }],
      };
    }

    if (name === "get_scrape_status") {
      const res = await apiFetch(`/api/v1/jobs/${args.job_id}`);
      if (!res.ok) return { isError: true, content: [{ type: "text", text: `Error (${res.status}): ${await res.text()}` }] };
      return { content: [{ type: "text", text: JSON.stringify(await res.json(), null, 2) }] };
    }

    if (name === "get_scrape_results") {
      const stRes = await apiFetch(`/api/v1/jobs/${args.job_id}`);
      if (stRes.ok) {
        const st = await stRes.json();
        const status = st.Status || st.status;
        if (status === "pending" || status === "working") {
          return { content: [{ type: "text", text: `Job ${args.job_id} is still '${status}'. Wait and retry.` }] };
        }
        if (status === "failed") {
          return { isError: true, content: [{ type: "text", text: `Job ${args.job_id} failed.` }] };
        }
      }

      const dlRes = await apiFetch(`/api/v1/jobs/${args.job_id}/download`);
      if (!dlRes.ok) return { isError: true, content: [{ type: "text", text: `Error (${dlRes.status}): ${await dlRes.text()}` }] };

      const records = parseCSV(await dlRes.text());
      const limit = Number(args.limit) > 0 ? Number(args.limit) : 20;
      const sliced = args.format === "full" ? records.slice(0, limit) : records.slice(0, limit).map(summarizeRecord);

      return {
        content: [{
          type: "text",
          text: JSON.stringify({ job_id: args.job_id, total_rows: records.length, returned: sliced.length, results: sliced }, null, 2),
        }],
      };
    }

    if (name === "list_recent_jobs") {
      const res = await apiFetch("/api/v1/jobs");
      if (!res.ok) return { isError: true, content: [{ type: "text", text: `Error (${res.status}): ${await res.text()}` }] };
      const jobs = await res.json();
      return { content: [{ type: "text", text: JSON.stringify(Array.isArray(jobs) ? jobs.slice(0, 15) : jobs, null, 2) }] };
    }

    return { isError: true, content: [{ type: "text", text: `Unknown tool: ${name}` }] };
  } catch (err) {
    return { isError: true, content: [{ type: "text", text: `Request failed: ${err.message}` }] };
  }
}

function send(msg) {
  process.stdout.write(`${JSON.stringify(msg)}\n`);
}

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on("line", async (line) => {
  if (!line.trim()) return;
  let req;
  try {
    req = JSON.parse(line);
  } catch {
    return;
  }

  if (req.id === undefined || req.id === null || String(req.method || "").startsWith("notifications/")) {
    return;
  }

  if (req.method === "initialize") {
    send({
      jsonrpc: "2.0",
      id: req.id,
      result: {
        protocolVersion: req.params?.protocolVersion === "2024-11-05" ? "2024-11-05" : "2025-03-26",
        capabilities: { tools: { listChanged: false } },
        serverInfo: { name: "google-maps-scraper", version: "1.0.0" },
      },
    });
  } else if (req.method === "ping") {
    send({ jsonrpc: "2.0", id: req.id, result: {} });
  } else if (req.method === "tools/list") {
    send({ jsonrpc: "2.0", id: req.id, result: { tools: TOOLS } });
  } else if (req.method === "tools/call") {
    const result = await callTool(req.params?.name, req.params?.arguments);
    send({ jsonrpc: "2.0", id: req.id, result });
  } else {
    send({ jsonrpc: "2.0", id: req.id, error: { code: -32601, message: `Method not found: ${req.method}` } });
  }
});
