// Infraglass viewer. Plain JavaScript, no dependencies, no build step.
// Every value from Terraform is written with textContent or SVG text nodes, never as HTML, so
// attribute values can't inject markup. Styles are set through the CSSOM (element.style), which
// the page's Content-Security-Policy allows, never through style attributes.
"use strict";

(() => {
  // ---------- constants ----------

  const NODE_W = 252;
  const NODE_H = 64;
  const GAP_X = 96;
  const GAP_Y = 18;
  const LEAD = 14; // the straight run into a node at the end of a link
  const SVG_NS = "http://www.w3.org/2000/svg";
  const BIG_GRAPH = 600;
  const DEPENDENCY_KINDS = ["reference", "depends_on"];
  const ACTION_BADGE = { create: "+", update: "~", replace: "±", delete: "−", read: "↻", forget: "⊘" };
  const ACTION_ORDER = ["create", "update", "replace", "delete", "read", "forget", "no-op"];
  const PLACEHOLDERS = ["(sensitive)", "(known after apply)", "(hidden)"];

  // Service categories, matched against the resource type in order. They are generic so the
  // picture reads the same for AWS, Google Cloud, Azure, Kubernetes and the rest.
  const CATEGORIES = [
    ["observability", "Logs and metrics", /(cloudwatch|_log_|_logs?$|log_group|metric|alarm|dashboard|monitor|trace|xray|insights)/],
    ["api", "APIs", /(api_?gateway|apigatewayv2|_api$|_api_|graphql|appsync)/],
    ["workflow", "Workflows", /(sfn|state_machine|workflow|pipeline|codebuild|codepipeline|glue|_job$|scheduler)/],
    ["messaging", "Messaging", /(sqs|sns|queue|topic|kinesis|event|pubsub|kafka|msk|mq_)/],
    ["secret", "Keys and secrets", /(kms|secret|key_pair|certificate|acm_|ssm_parameter|vault|_key$|_key_)/],
    ["database", "Databases", /(dynamodb|rds|_db_|_db$|database|_table|aurora|redshift|elasticache|docdb|neptune|opensearch|elasticsearch|sql|cosmos|bigtable|spanner|firestore|redis|memcache)/],
    ["storage", "Storage", /(s3_|_s3$|bucket|storage|efs|ebs|volume|disk|blob|ecr_|repository|backup|glacier|filesystem)/],
    ["compute", "Compute", /(lambda|function|instance|ecs|eks|container|task_definition|launch|autoscaling|batch|cluster|node_group|_vm|virtual_machine|compute|app_runner|beanstalk|bedrock|agent|runtime|deployment|pod|service$)/],
    ["network", "Networking", /(vpc|subnet|security_group|route|gateway|nat|_eip|network|_lb|lb_|load_balancer|listener|target_group|dns|route53|cloudfront|endpoint|peering|firewall|cdn|ingress)/],
    ["identity", "Identity and access", /(iam|role|policy|user|group|identity|oidc|saml|service_account|permission|caller)/],
  ];
  const CATEGORY_LABEL = Object.fromEntries(CATEGORIES.map(([k, label]) => [k, label]));
  CATEGORY_LABEL.other = "Other";

  // Simple 16x16 line icons drawn for this page (no third-party artwork).
  const ICONS = {
    compute: ["M5 5h6v6H5z", "M3 7h2M3 9h2M11 7h2M11 9h2M7 3v2M9 3v2M7 11v2M9 11v2"],
    database: ["M3 4.2c0-1.2 2.2-2.2 5-2.2s5 1 5 2.2-2.2 2.2-5 2.2-5-1-5-2.2z", "M3 4.2v7.6c0 1.2 2.2 2.2 5 2.2s5-1 5-2.2V4.2", "M3 8c0 1.2 2.2 2.2 5 2.2s5-1 5-2.2"],
    storage: ["M2.5 4.5h11l-1.4 8.6a1 1 0 0 1-1 .9H4.9a1 1 0 0 1-1-.9z", "M2.5 4.5c0-1.1 2.5-2 5.5-2s5.5.9 5.5 2"],
    network: ["M8 4.5V8M8 8l-4 3M8 8l4 3", "M6.5 2.5h3v2h-3zM2 11h3v2.5H2zM11 11h3v2.5h-3z"],
    identity: ["M8 1.8l5 2v4c0 3.3-2.1 5.4-5 6.5-2.9-1.1-5-3.2-5-6.5v-4z", "M6 8l1.5 1.5L10.5 6.5"],
    secret: ["M7.5 8a3 3 0 1 1-6 0 3 3 0 0 1 6 0z", "M7.5 8h7M12 8v2.5M14.5 8v2"],
    api: ["M5 4.5L1.8 8 5 11.5M11 4.5L14.2 8 11 11.5M9.3 3.5l-2.6 9"],
    messaging: ["M2 4h12v8H2z", "M2 4.5l6 4.5 6-4.5"],
    workflow: ["M2 2.5h4v3H2zM10 10.5h4v3h-4z", "M4 5.5v3.5h8v1.5"],
    observability: ["M1.5 8.5h3l2-4.5 3 8 2-5h3"],
    other: ["M8 1.8l5.5 3v6.4L8 14.2l-5.5-3V4.8z", "M2.5 4.8L8 7.9l5.5-3.1M8 7.9v6.3"],
  };

  const $ = (id) => document.getElementById(id);

  const state = {
    info: null,
    snap: null,
    byAddr: new Map(),
    view: "graph",
    selected: null,
    tab: "overview",
    search: "",
    edgeKinds: { dependency: true, value: true, grants: true },
    onlyFindings: false,
    blast: null,
    exploreTab: "network",
    runTab: "timeline",
    logFilter: { q: "", level: "", type: "", address: "" },
    hideData: false,
    filters: { category: null, module: null, action: null },
    runs: [],
    run: null,
    runChoice: "latest",
    runStatus: new Map(),
    runsSeen: false,
    layout: null,
    transform: { x: 40, y: 40, k: 1 },
    autoFit: true,
    sort: { key: "address", asc: true },
  };

  // ---------- DOM helpers ----------

  function el(tag, attrs, ...children) {
    const node = document.createElement(tag);
    setAttrs(node, attrs);
    append(node, children);
    return node;
  }

  function svg(tag, attrs, ...children) {
    const node = document.createElementNS(SVG_NS, tag);
    setAttrs(node, attrs);
    append(node, children);
    return node;
  }

  function setAttrs(node, attrs) {
    if (!attrs) return;
    for (const [k, v] of Object.entries(attrs)) {
      if (v === undefined || v === null || v === false) continue;
      if (k === "text") node.textContent = v;
      else if (k.startsWith("on") && typeof v === "function") node.addEventListener(k.slice(2), v);
      else node.setAttribute(k, v === true ? "" : String(v));
    }
  }

  function append(node, children) {
    for (const c of children.flat()) {
      if (c === null || c === undefined || c === false || c === "") continue;
      node.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
  }

  // ---------- static mode ----------
  // A static copy (an exported report, or the hosted demo) carries its data in the page or in a
  // JSON file next to it, and answers the same calls the server would.

  const STATIC = (() => {
    const inline = document.getElementById("infraglass-data");
    const meta = document.querySelector('meta[name="infraglass-data"]');
    if (!inline && !meta) return null;
    return {
      payload: null,
      frame: -1,
      async load() {
        if (this.payload) return this.payload;
        if (inline) this.payload = JSON.parse(inline.textContent);
        else {
          const res = await fetch(meta.content, { cache: "no-store" });
          if (!res.ok) throw new Error(`Couldn't load the demo data (${res.status}).`);
          this.payload = await res.json();
        }
        const p = this.payload;
        p.runs = p.runs || [];
        p.frames = p.frames || [];
        p.info.live = p.runs.length > 0 || p.frames.length > 0;
        return p;
      },
      runs() {
        const p = this.payload;
        if (p.frames.length) return this.frame >= 0 ? [p.frames[this.frame].run] : [];
        return p.runs;
      },
    };
  })();

  function runSummaryOf(run) {
    return { id: run.id, file: run.file, status: run.status, operation: run.operation, started: run.started, updated: run.updated, summary: run.summary };
  }

  async function staticApi(path) {
    const p = await STATIC.load();
    if (path === "/api/info") return p.info;
    if (path.startsWith("/api/snapshot")) return p.snapshot;
    if (path === "/api/runs") return { runs: STATIC.runs().map(runSummaryOf) };
    if (path.startsWith("/api/runs/")) {
      const id = decodeURIComponent(path.slice("/api/runs/".length));
      const runs = STATIC.runs();
      const run = id === "latest" ? runs[runs.length - 1] : runs.find((r) => r.id === id);
      if (!run) throw new Error("No such run.");
      return run;
    }
    throw new Error(`Not available in a static copy: ${path}`);
  }

  // Plays the demo's recorded frames on a loop, at real speed.
  function playFrames() {
    const frames = STATIC.payload.frames;
    if (!frames.length) return;
    const step = () => {
      STATIC.frame++;
      if (STATIC.frame >= frames.length) {
        STATIC.frame = -1;
        refreshRuns();
        setTimeout(step, 6000);
        return;
      }
      refreshRuns();
      const next = frames[STATIC.frame + 1];
      setTimeout(step, next ? Math.max(120, next.at - frames[STATIC.frame].at) : 9000);
    };
    setTimeout(step, 900);
  }

  async function api(path) {
    if (STATIC) return staticApi(path);
    const res = await fetch(path, { credentials: "same-origin", cache: "no-store" });
    if (res.status === 401) throw new Error("The session has ended: open the link infraglass printed in your terminal.");
    const body = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(body.error || `${res.status} ${res.statusText}`);
    return body;
  }

  // ---------- resource helpers ----------

  function providerShort(provider) {
    return String(provider || "").split("/").pop() || "";
  }

  function typeLabel(r) {
    const provider = providerShort(r.provider) || (r.type || "").split("_")[0];
    let t = r.type || "";
    // Shorten aws_s3_bucket to s3_bucket, but keep built-ins such as terraform_data whole.
    if (provider && provider !== "terraform" && t.startsWith(provider + "_")) t = t.slice(provider.length + 1);
    return t;
  }

  const categoryCache = new Map();
  function categoryOf(r) {
    const t = (r.type || "").toLowerCase();
    if (categoryCache.has(t)) return categoryCache.get(t);
    const provider = providerShort(r.provider) || t.split("_")[0];
    const rest = provider !== "terraform" && t.startsWith(provider + "_") ? t.slice(provider.length) : t;
    let found = "other";
    for (const [key, , re] of CATEGORIES) if (re.test(rest)) { found = key; break; }
    categoryCache.set(t, found);
    return found;
  }

  function iconFor(category, size) {
    const s = svg("svg", { viewBox: "0 0 16 16", width: size, height: size, "aria-hidden": "true", class: `icon cat-${category}` });
    for (const d of ICONS[category] || ICONS.other) s.append(svg("path", { d }));
    return s;
  }

  function catColor(category) {
    return `var(--c-${category})`;
  }

  function iconBadge(category, cls) {
    const box = el("span", { class: cls });
    box.style.background = `color-mix(in srgb, ${catColor(category)} 16%, transparent)`;
    const icon = iconFor(category, 14);
    icon.style.stroke = catColor(category);
    box.append(icon);
    return box;
  }

  function displayName(r) {
    let n = r.name || r.address;
    if (r.index !== undefined && r.index !== null) n += typeof r.index === "number" ? `[${r.index}]` : `["${r.index}"]`;
    if (r.deposed) n += " (deposed)";
    return n;
  }

  function moduleLabel(m) {
    return (m || "").replace(/module\./g, "").replace(/\./g, " › ");
  }

  function moduleKey(m) {
    return (m || "").replace(/\[[^\]]*\]/g, "");
  }

  function truncate(s, n) {
    s = String(s);
    return s.length > n ? s.slice(0, n - 1) + "…" : s;
  }

  // shortName fits a resource name in n characters without losing what tells instances apart:
  // the index or key stays whole and the middle of the name gives way, so
  // private_dns64_nat_gateway[0] and [1] still read differently.
  function shortName(s, n) {
    s = String(s);
    if (s.length <= n) return s;
    const m = s.match(/^(.*?)((?:\[[^\]]*\])+(?: \(deposed\))?)$/);
    const base = m ? m[1] : s;
    let suffix = m ? m[2] : "";
    // The key gets whatever a short name leaves, and at least half; a long one keeps its end.
    const budget = Math.min(suffix.length, Math.max(Math.floor(n / 2), n - base.length));
    if (suffix.length > budget) suffix = suffix.slice(0, Math.max(1, budget - 3)) + "…" + suffix.slice(-2);
    const room = n - suffix.length;
    if (base.length <= room) return base + suffix;
    const head = Math.ceil((room - 1) * 0.6), tail = room - 1 - head;
    return base.slice(0, head) + "…" + (tail > 0 ? base.slice(-tail) : "") + suffix;
  }


  function isDependency(e) {
    return e.kinds.some((k) => DEPENDENCY_KINDS.includes(k));
  }

  function edgeClass(e) {
    if (isDependency(e)) return "dependency";
    if (e.kinds.includes("value")) return "value";
    return "grants";
  }

  function fmtDuration(seconds) {
    if (!isFinite(seconds) || seconds < 0) return "";
    if (seconds < 1) return "<1s";
    if (seconds < 60) return `${Math.round(seconds)}s`;
    const m = Math.floor(seconds / 60);
    return `${m}m ${Math.round(seconds % 60)}s`;
  }

  function severityRank(s) {
    return { high: 3, medium: 2, low: 1 }[s] || 0;
  }

  function worstFinding(r) {
    let worst = null;
    for (const f of r.findings || []) if (!worst || severityRank(f.severity) > severityRank(worst)) worst = f.severity;
    return worst;
  }

  // ---------- live overlay ----------

  // A resource the run only refreshed isn't part of it: it shows as it is, not as waiting.
  function liveStatus(addr) {
    const st = state.run && state.run.resources ? state.run.resources[addr] : undefined;
    return st && st.phase !== "unchanged" ? st : undefined;
  }

  function isNoop(action) {
    return action === "noop" || action === "no-op" || action === "read";
  }

  // Resources a run is creating that the loaded state doesn't have yet.
  function ghostResources() {
    if (!state.run || !state.snap) return [];
    const out = [];
    for (const addr of state.run.order || []) {
      if (state.byAddr.has(addr)) continue;
      const st = state.run.resources[addr];
      if (!st || isNoop(st.action)) continue;
      out.push(parseAddress(addr, st.action));
    }
    return out;
  }

  function parseAddress(addr, action) {
    const parts = [];
    let cur = "", depth = 0, quote = false;
    for (const ch of addr) {
      if (quote) { cur += ch; if (ch === '"') quote = false; continue; }
      if (ch === '"') { quote = true; cur += ch; continue; }
      if (ch === "[") depth++;
      if (ch === "]") depth--;
      if (ch === "." && depth === 0) { parts.push(cur); cur = ""; continue; }
      cur += ch;
    }
    parts.push(cur);
    let i = 0;
    const mod = [];
    while (parts[i] === "module" && i + 1 < parts.length) { mod.push(parts[i], parts[i + 1]); i += 2; }
    const mode = parts[i] === "data" ? "data" : "managed";
    if (mode === "data") i++;
    const type = parts[i] || addr;
    const name = (parts[i + 1] || "").replace(/\[.*$/, "");
    return { address: addr, module: mod.join("."), mode, type, name, provider: type.split("_")[0], action, values: null, ghost: true, findings: [] };
  }

  // ---------- filtering ----------

  function allResources() {
    return state.snap ? state.snap.resources.concat(ghostResources()) : [];
  }

  function visibleResources() {
    if (!state.snap) return [];
    const f = state.filters;
    let list = allResources();
    if (state.hideData) list = list.filter((r) => r.mode !== "data");
    if (f.category) list = list.filter((r) => categoryOf(r) === f.category);
    if (f.module !== null) list = list.filter((r) => moduleKey(r.module) === f.module);
    if (f.action) list = list.filter((r) => (r.action || "no-op") === f.action);
    if (state.onlyFindings) {
      const keep = new Set(list.filter((r) => (r.findings || []).length).map((r) => r.address));
      // Keep what the risky resources can reach, so the context stays in view.
      for (const e of state.snap.edges) if (keep.has(e.from) && e.kinds.includes("grants")) keep.add(e.to);
      list = list.filter((r) => keep.has(r.address));
    }
    return list;
  }

  function matchesSearch(r) {
    const q = state.search.trim().toLowerCase();
    if (!q) return true;
    return r.address.toLowerCase().includes(q) || (r.type || "").toLowerCase().includes(q);
  }

  function visibleEdges(addrs) {
    return state.snap.edges.filter((e) => addrs.has(e.from) && addrs.has(e.to) && state.edgeKinds[edgeClass(e)]);
  }

  function filtersActive() {
    const f = state.filters;
    return !!(f.category || f.module !== null || f.action || state.onlyFindings);
  }

  function setFilter(key, value) {
    state.filters[key] = state.filters[key] === value ? null : value;
    state.autoFit = true;
    render();
  }

  // ---------- layout ----------

  // Layered layout: a resource sits one column right of the deepest thing it depends on, so
  // foundations are on the left and what uses them flows to the right. Rows within a column are
  // ordered by a few barycenter sweeps to cut down crossings.
  function computeLayout(resources, edges) {
    const deps = new Map(resources.map((r) => [r.address, []]));
    const users = new Map(resources.map((r) => [r.address, []]));
    for (const e of edges) {
      if (!isDependency(e) && !e.kinds.includes("value")) continue;
      deps.get(e.from).push(e.to);
      users.get(e.to).push(e.from);
    }
    const layer = new Map();
    const visiting = new Set();
    const depth = (a) => {
      if (layer.has(a)) return layer.get(a);
      if (visiting.has(a)) return 0;
      visiting.add(a);
      let d = 0;
      for (const t of deps.get(a)) d = Math.max(d, depth(t) + 1);
      visiting.delete(a);
      layer.set(a, d);
      return d;
    };
    for (const r of resources) depth(r.address);

    const columns = [];
    for (const r of resources) {
      const l = layer.get(r.address);
      (columns[l] = columns[l] || []).push(r);
    }
    const base = (a, b) => (a.module || "").localeCompare(b.module || "") || categoryOf(a).localeCompare(categoryOf(b)) || a.address.localeCompare(b.address);
    for (const col of columns) if (col) col.sort(base);
    const pos = new Map();
    columns.forEach((col) => col && col.forEach((r, i) => pos.set(r.address, i)));
    const bary = (r, neighbours) => {
      const ns = neighbours.get(r.address);
      if (!ns.length) return pos.get(r.address);
      return ns.reduce((s, a) => s + (pos.get(a) ?? 0), 0) / ns.length;
    };
    for (let sweep = 0; sweep < 8; sweep++) {
      const order = sweep % 2 === 0 ? [...columns.keys()] : [...columns.keys()].reverse();
      const neighbours = sweep % 2 === 0 ? deps : users;
      for (const c of order) {
        const col = columns[c];
        if (!col) continue;
        const score = new Map(col.map((r) => [r.address, bary(r, neighbours)]));
        col.sort((a, b) => score.get(a.address) - score.get(b.address) || base(a, b));
        col.forEach((r, i) => pos.set(r.address, i));
      }
    }
    const tallest = Math.max(1, ...columns.map((c) => (c ? c.length : 0)));
    const nodes = new Map();
    columns.forEach((col, c) => {
      if (!col) return;
      const offset = ((tallest - col.length) * (NODE_H + GAP_Y)) / 2;
      col.forEach((r, i) => nodes.set(r.address, { r, x: c * (NODE_W + GAP_X), y: offset + i * (NODE_H + GAP_Y) }));
    });
    const width = Math.max(1, columns.length) * (NODE_W + GAP_X) - GAP_X;
    const height = tallest * (NODE_H + GAP_Y) - GAP_Y;
    return { nodes, width, height };
  }

  // ---------- blast radius ----------

  const DEP_KINDS = ["reference", "depends_on", "value"];

  // Resources that depend on addr, directly and through others (what changing it can affect),
  // and what addr itself depends on.
  function blastRadius(addr) {
    const users = new Map(), uses = new Map();
    for (const e of state.snap.edges) {
      if (!e.kinds.some((k) => DEP_KINDS.includes(k))) continue;
      (users.get(e.to) || users.set(e.to, []).get(e.to)).push(e.from);
      (uses.get(e.from) || uses.set(e.from, []).get(e.from)).push(e.to);
    }
    const walk = (start, next) => {
      const seen = new Map([[start, 0]]);
      const queue = [start];
      while (queue.length) {
        const cur = queue.shift();
        for (const n of next.get(cur) || []) {
          if (seen.has(n)) continue;
          seen.set(n, seen.get(cur) + 1);
          queue.push(n);
        }
      }
      seen.delete(start);
      return seen;
    };
    return { down: walk(addr, users), up: walk(addr, uses) };
  }

  // ---------- graph ----------

  function renderGraph() {
    const root = $("graph");
    root.replaceChildren();
    const resources = visibleResources();
    const empty = $("empty");
    const zoom = document.querySelector("#graph-view .zoom");
    if (zoom) zoom.hidden = !resources.length;
    if (!resources.length) {
      empty.hidden = false;
      empty.replaceChildren(emptyMessage());
      state.layout = null;
      renderMinimap();
      return;
    }
    empty.hidden = true;
    const addrs = new Set(resources.map((r) => r.address));
    const edges = visibleEdges(addrs);
    const layout = computeLayout(resources, state.snap.edges.filter((e) => addrs.has(e.from) && addrs.has(e.to)));
    state.layout = layout;

    const defs = svg("defs", null, marker("arrow", "arrow"), marker("arrow-grants", "arrow grants"), marker("arrow-hot", "arrow hot"));
    const viewport = svg("g", { id: "viewport" });
    const edgeLayer = svg("g", { class: "edges" });
    const nodeLayer = svg("g", { class: "nodes" });
    viewport.append(edgeLayer, nodeLayer);
    root.append(defs, viewport);

    const selected = state.selected && layout.nodes.has(state.selected) ? state.selected : null;
    const related = new Set();
    if (selected) {
      related.add(selected);
      for (const e of edges) if (e.from === selected || e.to === selected) { related.add(e.from); related.add(e.to); }
    }
    let impact = null;
    if (state.blast && layout.nodes.has(state.blast)) {
      impact = blastRadius(state.blast);
      related.add(state.blast);
      for (const a of impact.down.keys()) related.add(a);
      for (const a of impact.up.keys()) related.add(a);
    }
    // Highlighted edges go last, so nothing covers them or their arrowheads.
    const ports = edgePorts(edges, layout);
    const isHot = (e) => selected && (e.from === selected || e.to === selected);
    for (const e of [...edges.filter((x) => !isHot(x)), ...edges.filter(isHot)]) {
      const path = edgePath(e, layout, selected, ports.get(e));
      if (path) edgeLayer.append(path);
    }
    for (const [addr, n] of layout.nodes) {
      const g = renderNode(n, addr === selected, (selected || impact) && !related.has(addr));
      if (impact && impact.down.has(addr)) g.classList.add("impact-down");
      if (impact && impact.up.has(addr)) g.classList.add("impact-up");
      if (impact && addr === state.blast) g.classList.add("impact-origin");
      nodeLayer.append(g);
    }
    applyTransform();
  }

  // Dependencies flow from the foundation (left) to what uses it; grants from the grantee to
  // what it can reach.
  function edgeEnds(e, layout) {
    const dep = layout.nodes.get(e.to), user = layout.nodes.get(e.from);
    if (!dep || !user) return null;
    return edgeClass(e) === "grants" ? [user, dep] : [dep, user];
  }

  // edgePorts spreads the edges leaving and entering each node along its side, ordered by where
  // the other end is, so arrowheads don't stack on one point and lines don't cross at the node.
  function edgePorts(edges, layout) {
    const outs = new Map(), ins = new Map(), sides = new Map();
    const push = (m, k, v) => { if (!m.has(k)) m.set(k, []); m.get(k).push(v); };
    for (const e of edges) {
      const ends = edgeEnds(e, layout);
      if (!ends) continue;
      if (sameColumn(ends)) push(sides, ends[0], { e, other: ends[1] }); // leaves by the left side
      else if (ends[1].x <= ends[0].x + NODE_W + 10) continue; // a link back keeps its own route
      else push(outs, ends[0], { e, other: ends[1] });
      push(ins, ends[1], { e, other: ends[0] });
    }
    const ports = new Map();
    const spread = (m, side) => {
      for (const list of m.values()) {
        list.sort((a, b) => a.other.y - b.other.y || a.other.x - b.other.x);
        list.forEach(({ e }, i) => {
          const y = NODE_H * (0.22 + 0.56 * ((i + 1) / (list.length + 1)));
          ports.set(e, { ...(ports.get(e) || {}), [side]: list.length === 1 ? NODE_H / 2 : y });
        });
      }
    };
    spread(outs, "out");
    spread(ins, "in");
    spread(sides, "side");
    return ports;
  }

  function edgePath(e, layout, selected, port) {
    const ends = edgeEnds(e, layout);
    if (!ends) return null;
    const cls = edgeClass(e);
    const hot = selected && (e.from === selected || e.to === selected);
    const [start, end] = ends;
    const x1 = start.x + NODE_W, y1 = start.y + (port && port.out !== undefined ? port.out : NODE_H / 2);
    const x2 = end.x, y2 = end.y + (port && port.in !== undefined ? port.in : NODE_H / 2);
    let d;
    if (x2 > x1 + 10) {
      // The curve ends in a short straight run, so the arrowhead sits in line with it even when
      // the line comes in steeply.
      const lead = Math.min(LEAD, (x2 - x1) / 3), xe = x2 - lead;
      const dx = Math.max(40, (xe - x1) / 2);
      d = `M${x1},${y1} C${x1 + dx},${y1} ${xe - dx},${y2} ${xe},${y2} L${x2},${y2}`;
    } else if (sameColumn(ends)) {
      // Both in one column: a bow out to the left, so the line doesn't run through the nodes
      // between them, and the arrow comes in from the left like every other.
      const ya = start.y + (port && port.side !== undefined ? port.side : NODE_H / 2);
      const bow = 22 + Math.min(30, Math.abs(y2 - ya) * 0.06), xe = end.x - LEAD;
      d = `M${start.x},${ya} C${start.x - bow},${ya} ${xe - bow},${y2} ${xe},${y2} L${end.x},${y2}`;
    } else {
      // Same or an earlier column: loop around underneath.
      const sx = start.x + NODE_W / 2, sy = start.y + NODE_H;
      const ex = end.x + NODE_W / 2, ey = end.y + NODE_H;
      const drop = 40 + Math.abs(sx - ex) * 0.08;
      d = `M${sx},${sy} C${sx},${Math.max(sy, ey) + drop} ${ex},${Math.max(sy, ey) + drop} ${ex},${ey}`;
    }
    // A highlighted access line stays orange, so its arrowhead does too.
    const markerId = cls === "grants" ? "arrow-grants" : hot ? "arrow-hot" : "arrow";
    return svg("path", {
      class: `edge ${cls}${hot ? " hot" : ""}${selected && !hot ? " dim" : ""}`, d, "marker-end": `url(#${markerId})`,
      "data-from": e.from, "data-to": e.to,
    }, svg("title", { text: edgeTitle(e) }));
  }

  function sameColumn(ends) {
    return Math.abs(ends[0].x - ends[1].x) < 1;
  }

  function markerFor(p) {
    return p.classList.contains("grants") ? "arrow-grants" : p.classList.contains("hot") ? "arrow-hot" : "arrow";
  }

  function edgeTitle(e) {
    const words = { reference: "refers to", depends_on: "depends on", value: "uses the value of", grants: "can access" };
    return `${e.from} ${e.kinds.map((k) => words[k] || k).join(", ")} ${e.to}${e.label ? `\n${e.label}` : ""}`;
  }

  function marker(id, cls) {
    // A fixed size in graph units, so thick and highlighted lines don't get oversized arrowheads.
    return svg("marker", { id, viewBox: "0 0 10 10", refX: 9, refY: 5, markerUnits: "userSpaceOnUse", markerWidth: 9, markerHeight: 9, orient: "auto-start-reverse" },
      svg("path", { d: "M0,0 L10,5 L0,10 z", class: cls }));
  }

  // patchGraph brings every drawn node up to date with the run, keeping the elements themselves.
  // It returns false when the graph needs a full render: nothing drawn yet, a different set of
  // resources (a placeholder appeared, say), or the blast-radius view.
  function patchGraph() {
    const layout = state.layout;
    const nodeLayer = $("graph").querySelector("#viewport > .nodes");
    if (!layout || !nodeLayer || state.blast) return false;
    const resources = visibleResources();
    if (resources.length !== layout.nodes.size || resources.some((r) => !layout.nodes.has(r.address))) return false;
    const selected = state.selected && layout.nodes.has(state.selected) ? state.selected : null;
    for (const g of nodeLayer.children) {
      const n = layout.nodes.get(g.dataset.address);
      if (!n) return false;
      morph(g, renderNode(n, g.dataset.address === selected, g.classList.contains("dim")));
    }
    return true;
  }

  // morph makes element a match fresh, touching only the attributes and children that differ.
  function morph(a, b) {
    if (a.isEqualNode(b)) return;
    for (const { name } of [...a.attributes]) if (!b.hasAttribute(name)) a.removeAttribute(name);
    for (const { name, value } of [...b.attributes]) if (a.getAttribute(name) !== value) a.setAttribute(name, value);
    const ak = [...a.childNodes], bk = [...b.childNodes];
    if (ak.length !== bk.length || ak.some((c, i) => c.nodeName !== bk[i].nodeName)) {
      a.replaceChildren(...bk);
      return;
    }
    ak.forEach((c, i) => {
      if (c.nodeType === 1) morph(c, bk[i]);
      else if (c.textContent !== bk[i].textContent) c.textContent = bk[i].textContent;
    });
  }

  function renderNode(n, isSelected, isDim) {
    const r = n.r;
    const st = liveStatus(r.address);
    const cat = categoryOf(r);
    const classes = ["node"];
    if (r.mode === "data") classes.push("data");
    if (r.ghost) classes.push("ghost");
    if (r.action && r.action !== "no-op") classes.push(`action-${r.action}`);
    if (st) classes.push(`phase-${st.phase}`);
    if (r.drifted) classes.push("drifted");
    if (isSelected) classes.push("selected");
    if (state.search) classes.push(matchesSearch(r) ? "match" : "dim");
    else if (isDim) classes.push("dim");

    const g = svg("g", { class: classes.join(" "), transform: `translate(${n.x},${n.y})`, tabindex: 0, role: "button", "aria-label": r.address, "data-address": r.address });
    g.append(svg("title", { text: r.address }));
    g.append(svg("rect", { class: "box", width: NODE_W, height: NODE_H }));
    const bg = svg("circle", { class: "icon-bg", cx: 26, cy: NODE_H / 2, r: 15 });
    bg.style.fill = catColor(cat);
    const icon = iconFor(cat, 18);
    icon.setAttribute("x", 17);
    icon.setAttribute("y", NODE_H / 2 - 9);
    icon.style.stroke = catColor(cat);
    g.append(bg, icon);

    const kind = (r.module ? moduleLabel(r.module) + " › " : "") + (r.mode === "data" ? "data · " : "") + typeLabel(r);
    g.append(svg("text", { class: "kind", x: 50, y: 26, text: truncate(kind, 32) }));
    g.append(svg("text", { class: "name", x: 50, y: 45, text: shortName(displayName(r), 25) }));

    let right = NODE_W - 12;
    const badge = ACTION_BADGE[r.action];
    if (badge) {
      g.append(svg("text", { class: `badge ${r.action}`, x: right, y: 22, "text-anchor": "end", text: badge }, svg("title", { text: r.action })));
      right -= 18;
    }
    const worst = worstFinding(r);
    if (worst) {
      const count = r.findings.length;
      g.append(svg("g", null,
        svg("circle", { class: `finding-dot ${worst}`, cx: right - 6, cy: 17, r: 8 }),
        svg("text", { class: "finding-text", x: right - 6, y: 20.5, "text-anchor": "middle", text: count > 9 ? "9+" : count }),
        svg("title", { text: `${count} access finding${count === 1 ? "" : "s"} (worst: ${worst})` })));
    }
    if (st) {
      const icons = { complete: "✓", errored: "✕", applying: "●", refreshing: "↻", pending: "…" };
      const label = st.phase === "applying" && st.elapsed_seconds ? fmtDuration(st.elapsed_seconds) : "";
      g.append(svg("text", { class: `phase-icon ${st.phase}`, x: NODE_W - 12, y: 47, "text-anchor": "end", text: `${label} ${icons[st.phase] || ""}`.trim() },
        svg("title", { text: `${st.phase}${st.action ? " · " + st.action : ""}` })));
    }
    g.addEventListener("click", (ev) => { ev.stopPropagation(); select(r.address); });
    g.addEventListener("keydown", (ev) => { if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); select(r.address); } });
    g.addEventListener("mouseenter", () => highlight(r.address, true));
    g.addEventListener("mouseleave", () => highlight(r.address, false));
    return g;
  }

  function highlight(addr, on) {
    if (state.selected) return;
    const raise = [];
    for (const p of $("graph").querySelectorAll(".edge")) {
      const touches = p.dataset.from === addr || p.dataset.to === addr;
      p.classList.toggle("hot", on && touches);
      p.classList.toggle("dim", on && !touches);
      // The arrowhead takes the line's colour, and a highlighted line goes on top.
      p.setAttribute("marker-end", `url(#${markerFor(p)})`);
      if (on && touches) raise.push(p);
    }
    for (const p of raise) p.parentNode.append(p);
  }

  function emptyMessage() {
    if (!state.snap) return el("div", { text: "Loading…" });
    if (!state.snap.resources.length && !ghostResources().length) {
      return el("div", { class: "empty-card" },
        el("h3", { text: "Nothing has been applied here yet" }),
        el("p", { class: "muted", text: "Infraglass shows the state once there is one. To see what a change will do first, open a saved plan; to watch it build, record the apply:" }),
        el("pre", { text: "terraform plan -out=tfplan\ninfraglass serve --plan-file tfplan\n\nterraform apply -json tfplan | infraglass record" }));
    }
    return el("div", { class: "empty-card" },
      el("h3", { text: "No resources match" }),
      el("p", { class: "muted", text: "Change the search or clear the filters to see more." }),
      el("button", { type: "button", class: "btn", text: "Clear filters", onclick: clearFilters }));
  }

  // ---------- pan, zoom, minimap ----------

  function applyTransform() {
    const vp = $("viewport");
    if (vp) {
      const { x, y, k } = state.transform;
      vp.setAttribute("transform", `translate(${x},${y}) scale(${k})`);
      // Zoomed far out, the type line would be unreadable: show bigger names instead.
      $("graph").classList.toggle("lod-far", k < 0.62);
    }
    updateMinimapView();
  }

  function fit(tries = 0) {
    if (!state.layout) return;
    const box = $("graph").getBoundingClientRect();
    if ((box.width < 80 || box.height < 80) && tries < 30) {
      requestAnimationFrame(() => fit(tries + 1));
      return;
    }
    state.autoFit = true;
    const pad = 48;
    const top = $("filters").hidden ? pad : pad + 30;
    const k = Math.min(1.15, Math.max(0.06, Math.min((box.width - pad * 2) / state.layout.width, (box.height - top - pad) / state.layout.height)));
    state.transform = { k, x: (box.width - state.layout.width * k) / 2, y: top + Math.max(0, (box.height - top - pad - state.layout.height * k) / 2) };
    applyTransform();
  }

  function zoomAt(factor, cx, cy) {
    state.autoFit = false;
    const t = state.transform;
    const k = Math.min(3, Math.max(0.05, t.k * factor));
    const f = k / t.k;
    state.transform = { k, x: cx - (cx - t.x) * f, y: cy - (cy - t.y) * f };
    applyTransform();
  }

  // A mouse wheel moves in line or page steps, or in large whole-pixel steps with nothing
  // sideways; a trackpad scrolls in small, often fractional pixels and often sideways too.
  function isMouseWheel(ev, dx, dy) {
    if (ev.deltaMode !== 0) return true;
    return dx === 0 && Math.abs(dy) >= 40 && Number.isInteger(ev.deltaY);
  }

  function zoomCentre(factor) {
    const b = $("graph").getBoundingClientRect();
    zoomAt(factor, b.width / 2, b.height / 2);
  }

  function centreOn(addr) {
    if (!state.layout) return;
    const n = state.layout.nodes.get(addr);
    if (!n) return;
    state.autoFit = false;
    const box = $("graph").getBoundingClientRect();
    const k = Math.max(state.transform.k, 0.75);
    state.transform = { k, x: box.width / 2 - (n.x + NODE_W / 2) * k, y: box.height / 2 - (n.y + NODE_H / 2) * k };
    applyTransform();
  }

  function setupPanZoom() {
    const root = $("graph");
    let drag = null;
    root.addEventListener("pointerdown", (ev) => {
      if (ev.target.closest(".node")) return;
      drag = { x: ev.clientX, y: ev.clientY, t: { ...state.transform }, moved: false };
      root.setPointerCapture(ev.pointerId);
      root.classList.add("panning");
    });
    root.addEventListener("pointermove", (ev) => {
      if (!drag) return;
      const dx = ev.clientX - drag.x, dy = ev.clientY - drag.y;
      if (Math.abs(dx) + Math.abs(dy) > 3) { drag.moved = true; state.autoFit = false; }
      state.transform = { ...drag.t, x: drag.t.x + dx, y: drag.t.y + dy };
      applyTransform();
    });
    const end = (ev) => {
      if (!drag) return;
      const moved = drag.moved;
      drag = null;
      root.classList.remove("panning");
      if (!moved && ev.type === "pointerup" && !ev.target.closest(".node")) select(null);
    };
    root.addEventListener("pointerup", end);
    root.addEventListener("pointercancel", end);
    // Each input zooms the way it does elsewhere: a trackpad pinch (sent as ctrl+wheel with small
    // steps) follows the fingers, a mouse wheel moves a fixed step per notch, and two-finger
    // scrolling pans. Zooming always keeps the point under the pointer still.
    root.addEventListener("wheel", (ev) => {
      ev.preventDefault();
      const box = root.getBoundingClientRect();
      const cx = ev.clientX - box.left, cy = ev.clientY - box.top;
      const px = ev.deltaMode === 1 ? 16 : ev.deltaMode === 2 ? box.height : 1;
      const dy = ev.deltaY * px, dx = ev.deltaX * px;
      if (ev.ctrlKey || ev.metaKey) {
        zoomAt(Math.exp(-dy * 0.01), cx, cy);
      } else if (isMouseWheel(ev, dx, dy)) {
        zoomAt(dy < 0 ? 1.2 : 1 / 1.2, cx, cy);
      } else {
        state.autoFit = false;
        state.transform.x -= dx;
        state.transform.y -= dy;
        applyTransform();
      }
    }, { passive: false });
    root.addEventListener("dblclick", (ev) => {
      if (ev.target.closest(".node")) return;
      const box = root.getBoundingClientRect();
      zoomAt(ev.shiftKey ? 1 / 1.6 : 1.6, ev.clientX - box.left, ev.clientY - box.top);
    });
    $("zoom-in").addEventListener("click", () => zoomCentre(1.4));
    $("zoom-out").addEventListener("click", () => zoomCentre(1 / 1.4));
    $("zoom-fit").addEventListener("click", () => fit());
    // Keep the whole graph in view as the window changes, until the person pans or zooms.
    new ResizeObserver(() => {
      if (state.view === "graph" && state.autoFit) fit(); else updateMinimapView();
    }).observe($("graph-view"));

    const mm = $("minimap");
    let mmDrag = false;
    const jump = (ev) => {
      if (!state.layout) return;
      const ctm = mm.getScreenCTM();
      if (!ctm) return;
      const p = new DOMPoint(ev.clientX, ev.clientY).matrixTransform(ctm.inverse());
      const box = $("graph").getBoundingClientRect();
      const k = state.transform.k;
      state.autoFit = false;
      state.transform = { k, x: box.width / 2 - p.x * k, y: box.height / 2 - p.y * k };
      applyTransform();
    };
    mm.addEventListener("pointerdown", (ev) => { mmDrag = true; mm.setPointerCapture(ev.pointerId); jump(ev); });
    mm.addEventListener("pointermove", (ev) => { if (mmDrag) jump(ev); });
    mm.addEventListener("pointerup", () => { mmDrag = false; });
  }

  function renderMinimap() {
    const mm = $("minimap");
    mm.replaceChildren();
    const layout = state.layout;
    if (!layout || layout.nodes.size < 2) { mm.toggleAttribute("hidden", true); return; }
    const pad = 40;
    mm.setAttribute("viewBox", `${-pad} ${-pad} ${layout.width + pad * 2} ${layout.height + pad * 2}`);
    for (const n of layout.nodes.values()) {
      const rect = svg("rect", { class: "mm-node", x: n.x, y: n.y, width: NODE_W, height: NODE_H, rx: 10 });
      rect.style.fill = catColor(categoryOf(n.r));
      mm.append(rect);
    }
    mm.append(svg("rect", { class: "mm-view", id: "mm-view" }));
    updateMinimapView();
  }

  function updateMinimapView() {
    const mm = $("minimap");
    const view = $("mm-view");
    if (!state.layout || !view) { mm.toggleAttribute("hidden", true); return; }
    const box = $("graph").getBoundingClientRect();
    const { x, y, k } = state.transform;
    const vx = -x / k, vy = -y / k, vw = box.width / k, vh = box.height / k;
    view.setAttribute("x", vx); view.setAttribute("y", vy);
    view.setAttribute("width", Math.max(0, vw)); view.setAttribute("height", Math.max(0, vh));
    const L = state.layout;
    const fits = vx <= 0 && vy <= 0 && vx + vw >= L.width && vy + vh >= L.height;
    // `hidden` is an HTML property; on an SVG element only the attribute works.
    mm.toggleAttribute("hidden", fits || state.view !== "graph");
  }

  // ---------- table ----------

  function renderTable() {
    const rows = $("rows");
    rows.replaceChildren();
    const linkCount = new Map();
    for (const e of state.snap ? state.snap.edges : []) {
      linkCount.set(e.from, (linkCount.get(e.from) || 0) + 1);
      linkCount.set(e.to, (linkCount.get(e.to) || 0) + 1);
    }
    const list = visibleResources().filter(matchesSearch);
    const key = state.sort.key;
    const val = (r) => {
      switch (key) {
        case "phase": return (liveStatus(r.address) || {}).phase || "";
        case "findings": return (r.findings || []).length * 10 + severityRank(worstFinding(r));
        case "links": return linkCount.get(r.address) || 0;
        case "category": return CATEGORY_LABEL[categoryOf(r)] + " " + r.type;
        default: return r[key] || "";
      }
    };
    list.sort((a, b) => {
      const va = val(a), vb = val(b);
      const c = typeof va === "number" ? va - vb : String(va).localeCompare(String(vb));
      return state.sort.asc ? c : -c;
    });
    for (const th of document.querySelectorAll(".grid th")) {
      th.classList.toggle("sorted", th.dataset.sort === key);
      th.classList.toggle("asc", th.dataset.sort === key && state.sort.asc);
    }
    for (const r of list) {
      const st = liveStatus(r.address);
      const worst = worstFinding(r);
      const cat = categoryOf(r);
      rows.append(el("tr", { class: r.address === state.selected ? "selected" : null, onclick: () => select(r.address) },
        el("td", { class: "addr", text: r.address }),
        el("td", null, el("span", { class: "svc" }, iconBadge(cat, "side-icon"), r.type)),
        el("td", { text: moduleLabel(r.module) || "root" }),
        el("td", null, r.action ? el("span", { class: `pill ${r.action}`, text: r.action }) : ""),
        el("td", null, st ? el("span", { class: `pill ${st.phase}`, text: st.phase }) : ""),
        el("td", null, worst ? el("span", { class: `pill ${worst}`, text: `${r.findings.length} · ${worst}` }) : ""),
        el("td", { text: linkCount.get(r.address) || 0 })));
    }
    if (!list.length) {
      const text = state.snap && !state.snap.resources.length ? "Nothing has been applied here yet." : "No resources match the search or filters.";
      rows.append(el("tr", null, el("td", { colspan: 7, class: "muted", text })));
    }
  }

  // ---------- timeline ----------

  function renderTimeline(view) {
    view.replaceChildren();
    const run = state.run;
    if (!run) {
      view.append(el("div", { class: "empty" }, el("div", { class: "empty-card" },
        el("h3", { text: state.info && state.info.live ? "No run recorded yet" : "Live runs are off" }),
        el("p", { class: "muted", text: "Record an apply and its timeline appears here as it runs, one bar per resource, like a build's stage view:" }),
        el("pre", { text: "terraform apply -json tfplan | infraglass record" }))));
      return;
    }
    const start = run.started ? Date.parse(run.started) : null;
    const updated = run.updated ? Date.parse(run.updated) : start;
    const rows = (run.order || []).map((addr) => run.resources[addr]).filter((st) => st && !isNoop(st.action) && st.phase !== "unchanged");
    rows.sort((a, b) => (a.started ? Date.parse(a.started) : Infinity) - (b.started ? Date.parse(b.started) : Infinity) || a.address.localeCompare(b.address));
    const endOf = (st) => (st.ended ? Date.parse(st.ended) : st.started ? Math.max(updated, Date.parse(st.started)) : null);
    let last = updated || 0;
    for (const st of rows) { const e = endOf(st); if (e && e > last) last = e; }
    const total = start && last > start ? (last - start) / 1000 : 1;
    const p = progressOf(run);

    view.append(el("div", { class: "tl-head" },
      el("span", { class: `dot ${run.status}` }),
      el("h2", { text: statusTitle(run.status) + (run.operation ? ` · ${run.operation}` : "") }),
      el("span", { class: "stat-inline" }, el("strong", { text: `${p.done}/${p.total}` }), " done"),
      p.errored ? el("span", { class: "stat-inline" }, el("strong", { text: p.errored }), " failed") : "",
      el("span", { class: "stat-inline" }, el("strong", { text: fmtDuration(total) || "0s" }), " elapsed"),
      run.started ? el("span", { class: "stat-inline", text: new Date(run.started).toLocaleString() }) : "",
      el("span", { class: "stat-inline", text: run.terraform_version ? `Terraform ${run.terraform_version}` : "" })));

    const ticks = el("div", { class: "tl-ticks" });
    const step = niceStep(total);
    for (let s = 0; s <= total + 0.001; s += step) {
      const t = el("span", { text: s === 0 ? "0s" : fmtDuration(s) });
      t.style.left = `${(s / total) * 100}%`;
      ticks.append(t);
    }
    view.append(el("div", { class: "tl-axis" }, el("span", { class: "muted small", text: `${rows.length} resources` }), ticks));

    const list = el("div", { class: "tl" });
    for (const st of rows) {
      const r = findResource(st.address);
      const cat = r ? categoryOf(r) : categoryOf(parseAddress(st.address));
      const track = el("div", { class: "tl-track" });
      const grid = el("div", { class: "tl-grid" });
      for (let s = step; s < total; s += step) {
        const i = el("i");
        i.style.left = `${(s / total) * 100}%`;
        grid.append(i);
      }
      track.append(grid);
      const s0 = st.started && start ? (Date.parse(st.started) - start) / 1000 : null;
      const e0 = endOf(st);
      if (s0 === null) {
        const bar = el("div", { class: "tl-bar pending", title: "waiting" });
        bar.style.left = "0"; bar.style.width = "100%";
        track.append(bar);
      } else {
        const dur = Math.max(0, (e0 - Date.parse(st.started)) / 1000);
        const bar = el("div", { class: `tl-bar ${st.phase} ${st.action === "delete" ? "delete" : ""}`, title: `${st.action || ""} · ${st.phase} · ${fmtDuration(dur)}` });
        bar.style.left = `${(s0 / total) * 100}%`;
        bar.style.width = `${Math.max(0.4, (dur / total) * 100)}%`;
        track.append(bar);
        const label = el("span", { class: "tl-dur", text: `${fmtDuration(dur)}${st.phase === "errored" ? " · failed" : ""}` });
        const after = ((s0 + dur) / total) * 100;
        if (after < 88) label.style.left = `calc(${after}% + 6px)`; else label.style.right = `calc(${100 - (s0 / total) * 100}% + 6px)`;
        track.append(label);
      }
      list.append(el("div", { class: `tl-row${st.address === state.selected ? " selected" : ""}`, onclick: () => select(st.address) },
        el("div", { class: "tl-label", title: st.address }, iconBadge(cat, "side-icon"), el("span", { class: "t", text: st.address })),
        track));
    }
    view.append(list);
  }

  function niceStep(total) {
    const target = total / 6;
    for (const s of [1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600]) if (s >= target) return s;
    return 3600;
  }

  // ---------- runs: history, timeline, logs, plan vs apply ----------

  function renderRuns() {
    const view = $("runs-view");
    view.replaceChildren();
    if (!state.runs.length) {
      view.append(el("div", { class: "runs-empty" }, el("div", { class: "empty-card" },
        el("h3", { text: "No runs recorded yet" }),
        el("p", { class: "muted", text: "Pipe a Terraform command into infraglass record and its runs appear here: a timeline per resource, the full log, and how the apply went against the plan." }),
        el("pre", { text: "terraform plan -out=tfplan\nterraform apply -json tfplan | infraglass record" }))));
      return;
    }
    const list = el("div", { class: "runs-list" }, el("div", { class: "runs-list-head", text: `Runs · ${state.runs.length}` }));
    const runs = state.runs.slice().reverse();
    if (!runs.length) list.append(el("p", { class: "muted small pad", text: "No runs yet. Pipe an apply into infraglass record and it appears here." }));
    for (const r of runs) {
      const active = state.run && state.run.id === r.id;
      const secs = r.started && r.updated ? (Date.parse(r.updated) - Date.parse(r.started)) / 1000 : 0;
      list.append(el("button", { type: "button", class: `run-row${active ? " active" : ""}`, onclick: () => { state.runChoice = r.id; refreshRuns(); } },
        el("span", { class: `dot ${r.status}` }),
        el("span", { class: "run-main" },
          el("strong", { text: `${(r.operation || "run")} · ${statusTitle(r.status)}` }),
          el("span", { class: "muted small", text: `${r.started ? new Date(r.started).toLocaleString() : r.id}${secs ? " · " + fmtDuration(secs) : ""}` })),
        r.summary ? el("span", { class: "run-sum", text: `+${r.summary.add} ~${r.summary.change} −${r.summary.remove}` }) : ""));
    }
    if (runs.length) {
      list.append(el("button", { type: "button", class: `run-row follow${state.runChoice === "latest" ? " active" : ""}`, onclick: () => { state.runChoice = "latest"; refreshRuns(); } }, el("span", { text: "Follow the latest run" })));
    }
    const main = el("div", { class: "runs-main" });
    const tabs = el("div", { class: "tabs" }, ["timeline", "logs", "outcome"].map((t) =>
      el("button", { type: "button", role: "tab", "aria-selected": String(state.runTab === t), text: { timeline: "Timeline", logs: "Logs", outcome: "Plan vs apply" }[t], onclick: () => { state.runTab = t; renderRuns(); } })));
    const body = el("div", { class: "runs-body" });
    main.append(tabs, body);
    view.append(list, main);
    if (state.runTab === "logs") renderLogViewer(body);
    else if (state.runTab === "outcome") renderOutcome(body);
    else renderTimeline(body);
  }

  function renderLogViewer(body) {
    const run = state.run;
    if (!run) { body.append(el("p", { class: "muted pad", text: "No run selected." })); return; }
    const f = state.logFilter;
    const addrs = [...new Set((run.log || []).map((l) => l.address).filter(Boolean))].sort();
    const types = [...new Set((run.log || []).map((l) => l.type).filter(Boolean))].sort();
    const q = el("input", { class: "filter", type: "search", placeholder: "Search the log", value: f.q, "aria-label": "Search the log" });
    const sel = (key, label, options) => {
      const s = el("select", { "aria-label": label, onchange: (ev) => { f[key] = ev.target.value; draw(); } },
        el("option", { value: "", text: label }), options.map((o) => el("option", { value: o, text: o })));
      s.value = f[key];
      return s;
    };
    const lines = el("div", { class: "log-table" });
    const count = el("span", { class: "muted small" });
    const visible = () => (run.log || []).filter((l) =>
      (!f.level || l.level === f.level) && (!f.type || l.type === f.type) && (!f.address || l.address === f.address) &&
      (!f.q || l.text.toLowerCase().includes(f.q.toLowerCase())));
    const draw = () => {
      const rows = visible();
      count.textContent = `${rows.length} of ${(run.log || []).length} lines`;
      lines.replaceChildren(...rows.map((l) => el("div", { class: `log-row ${l.level || ""}` },
        el("span", { class: "log-time", text: l.time ? new Date(l.time).toLocaleTimeString() : "" }),
        el("span", { class: `pill ${l.level === "error" ? "errored" : l.level === "warn" ? "update" : "no-op"}`, text: l.level || "info" }),
        l.address ? el("button", { type: "button", class: "linkish", text: l.address, title: "Show this resource", onclick: () => { select(l.address); setView("graph"); } }) : el("span"),
        el("span", { class: "log-text", text: l.text }))));
      for (const d of run.diagnostics || []) {
        if (f.level && f.level !== (d.severity === "error" ? "error" : "warn")) continue;
        lines.append(el("div", { class: `log-row ${d.severity === "error" ? "error" : "warn"}` }, el("span", { class: "log-time" }),
          el("span", { class: `pill ${d.severity === "error" ? "errored" : "update"}`, text: d.severity }),
          d.address ? el("button", { type: "button", class: "linkish", text: d.address, onclick: () => { select(d.address); setView("graph"); } }) : el("span"),
          el("span", { class: "log-text", text: `${d.summary}${d.detail ? "\n" + d.detail : ""}` })));
      }
    };
    q.addEventListener("input", () => { f.q = q.value; draw(); });
    const copy = el("button", { type: "button", class: "btn", text: "Copy", onclick: async () => {
      try { await navigator.clipboard.writeText(visible().map((l) => `${l.time || ""} ${l.level || ""} ${l.text}`).join("\n")); toast("Log lines copied"); } catch { toast("Couldn't copy", "failed"); }
    } });
    const download = el("button", { type: "button", class: "btn", text: "Download", title: "The lines shown, already redacted", onclick: () => {
      const blob = new Blob([visible().map((l) => `${l.time || ""}\t${l.level || ""}\t${l.address || ""}\t${l.text}`).join("\n") + "\n"], { type: "text/plain" });
      const url = URL.createObjectURL(blob);
      const a = el("a", { href: url, download: `${run.id.replace(/[^\w.-]+/g, "-")}.log` });
      document.body.append(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000);
    } });
    body.append(el("div", { class: "log-tools" }, q,
      sel("level", "Any level", ["info", "warn", "error"]), sel("type", "Any event", types), sel("address", "Any resource", addrs), count, copy, download));
    if (run.output_omitted) body.append(el("p", { class: "muted small pad", text: "Provisioner output and diagnostic messages were left out of this report." }));
    body.append(lines);
    draw();
  }

  function renderOutcome(body) {
    const run = state.run;
    if (!run || !state.snap || state.snap.source !== "plan") {
      body.append(el("div", { class: "empty-card inline" }, el("h3", { text: "Plan vs apply" }),
        el("p", { class: "muted", text: "Open a saved plan (serve --plan-file, or export --plan-file with --run) and record its apply to see, for every planned change, whether it was applied, failed or never attempted." })));
      return;
    }
    const rows = [];
    const planned = state.snap.resources.filter((r) => ["create", "update", "replace", "delete", "forget"].includes(r.action));
    const counts = { applied: 0, failed: 0, incomplete: 0, "in-progress": 0, "not-attempted": 0, unplanned: 0 };
    for (const r of planned) {
      const st = run.resources[r.address];
      let result = "not-attempted";
      if (st && st.phase === "complete") result = "applied";
      else if (st && st.phase === "errored") result = "failed";
      else if (run.status === "running") result = "in-progress";
      else if (st && st.started) result = "incomplete";
      counts[result]++;
      rows.push([r.address, r.action, result, st ? st.elapsed_seconds : 0, st && st.errors ? st.errors[0] : ""]);
    }
    for (const addr of run.order || []) {
      const st = run.resources[addr];
      if (planned.some((r) => r.address === addr) || !st || !st.started) continue;
      counts.unplanned++;
      rows.push([addr, "", "unplanned", st.elapsed_seconds, ""]);
    }
    body.append(el("div", { class: "outcome-sum" },
      Object.entries(counts).filter(([, n]) => n).map(([k, n]) => el("span", { class: `pill ${k === "applied" ? "complete" : k === "failed" || k === "incomplete" ? "errored" : k === "unplanned" ? "update" : "pending"}`, text: `${n} ${k}` }))));
    body.append(el("table", { class: "grid" }, el("thead", null, el("tr", null, ["Resource", "Planned", "Result", "Took", "Error"].map((h) => el("th", { text: h })))),
      el("tbody", null, rows.map(([addr, action, result, secs, err]) => el("tr", { onclick: () => select(addr) },
        el("td", { class: "addr", text: addr }), el("td", null, action ? el("span", { class: `pill ${action}`, text: action }) : ""),
        el("td", null, el("span", { class: `pill ${result === "applied" ? "complete" : result === "failed" || result === "incomplete" ? "errored" : "pending"}`, text: result })),
        el("td", { text: secs ? fmtDuration(secs) : "" }), el("td", { text: err || "" }))))));
  }

  // ---------- explorers ----------

  function renderExplore() {
    const view = $("explore-view");
    view.replaceChildren();
    const ins = (state.snap && state.snap.insights) || {};
    const tabs = [["network", "Network"], ["iam", "Identity and access"], ["dynamodb", "DynamoDB"]];
    view.append(el("div", { class: "tabs explore-tabs" }, tabs.map(([k, label]) =>
      el("button", { type: "button", role: "tab", "aria-selected": String(state.exploreTab === k), text: label, onclick: () => { state.exploreTab = k; renderExplore(); } }))));
    const body = el("div", { class: "explore-body" });
    view.append(body);
    const none = (what) => body.append(el("div", { class: "empty-card inline" }, el("h3", { text: `No ${what} in this ${state.snap ? state.snap.source : "snapshot"}` }),
      el("p", { class: "muted", text: "The explorers read AWS resources from Terraform state or plans. Try infraglass demo to see them with a sample stack." })));
    if (state.exploreTab === "network") { if (ins.network) networkView(body, ins.network); else none("VPCs or security groups"); }
    if (state.exploreTab === "iam") { if (ins.iam) iamView(body, ins.iam); else none("IAM roles or resource policies"); }
    if (state.exploreTab === "dynamodb") { if ((ins.dynamodb || []).length) dynamoView(body, ins.dynamodb); else none("DynamoDB tables"); }
  }

  function addrLink(addr, label) {
    const r = findResource(addr);
    return el("button", { type: "button", class: "chip-link", title: addr, onclick: () => select(addr) },
      r ? iconBadge(categoryOf(r), "side-icon") : "", el("span", { text: label || addr }));
  }

  function badge(text, cls) { return el("span", { class: `pill ${cls || "no-op"}`, text }); }

  function findingList(fs) {
    return (fs || []).length ? el("div", null, fs.map((f) => el("div", { class: "finding" }, badge(f.severity, f.severity), el("span", { text: f.message })))) : "";
  }

  function networkView(body, n) {
    for (const vpc of n.vpcs) {
      const card = el("section", { class: "xcard" },
        el("div", { class: "xcard-head" }, addrLink(vpc.address, `VPC ${vpc.name || vpc.id || vpc.address}`), el("span", { class: "muted", text: vpc.cidr || "" }),
          el("span", { class: "spacer" }), ...vpc.gateways.map((g) => el("span", { class: "gw" }, badge(g.kind, g.kind === "internet" ? "create" : "read"), addrLink(g.address, g.address.split(".").pop())))));
      const grid = el("div", { class: "subnets" });
      for (const sn of vpc.subnets) {
        grid.append(el("div", { class: `subnet ${sn.public ? "public" : "private"}` },
          el("div", { class: "subnet-head" }, badge(sn.public ? "public" : "private", sn.public ? "update" : "complete"), addrLink(sn.address, sn.name || sn.address), el("span", { class: "muted small", text: `${sn.cidr || ""} · ${sn.zone || ""}` })),
          el("p", { class: "muted small", text: sn.reason }),
          el("div", { class: "placed" }, sn.resources.length ? sn.resources.map((a) => addrLink(a)) : el("span", { class: "muted small", text: "Nothing placed here" }))));
      }
      card.append(grid);
      if (vpc.route_tables.length) {
        card.append(el("div", { class: "section-title", text: "Route tables" }), el("table", { class: "grid compact" },
          el("thead", null, el("tr", null, ["Route table", "Destination", "Target", "Subnets"].map((h) => el("th", { text: h })))),
          el("tbody", null, vpc.route_tables.flatMap((rt) => (rt.routes.length ? rt.routes : [{}]).map((r, i) => el("tr", null,
            el("td", null, i === 0 ? addrLink(rt.address, rt.address.split(".").pop() + (rt.main ? " (main)" : "")) : ""),
            el("td", { text: r.destination || "" }),
            el("td", null, r.target_address ? addrLink(r.target_address, `${r.target_kind} ${r.target}`) : el("span", { text: r.target ? `${r.target_kind} ${r.target}` : "" })),
            el("td", { text: i === 0 ? String(rt.subnets.length) : "" })))))));
      }
      body.append(card);
    }
    if (n.security_groups.length) {
      body.append(el("section", { class: "xcard" }, el("div", { class: "xcard-head" }, el("strong", { text: `Security groups · ${n.security_groups.length}` })),
        el("table", { class: "grid compact" }, el("thead", null, el("tr", null, ["Group", "Inbound", "Used by", "Findings"].map((h) => el("th", { text: h })))),
          el("tbody", null, n.security_groups.map((sg) => el("tr", null,
            el("td", null, addrLink(sg.address, sg.name || sg.address)),
            el("td", null, sg.ingress.length ? sg.ingress.map((r) => el("div", { class: "rule", text: `${r.protocol} ${r.ports} ← ${r.sources.join(", ") || "—"}` })) : el("span", { class: "muted", text: "none" })),
            el("td", null, sg.used_by.length ? sg.used_by.map((a) => addrLink(a)) : el("span", { class: "muted", text: "unused" })),
            el("td", null, findingList(sg.findings))))))));
    }
  }

  function iamView(body, iam) {
    body.append(el("div", { class: "note" }, el("strong", { text: "Observed, not effective. " }), iam.not_evaluated.join(" ")));
    const roles = el("section", { class: "xcard" }, el("div", { class: "xcard-head" }, el("strong", { text: `Roles · ${iam.roles.length}` })));
    for (const role of iam.roles) {
      const d = el("details", { class: "role", open: iam.roles.length <= 4 });
      const worst = (role.findings || [])[0];
      d.append(el("summary", null, addrLink(role.address, role.name || role.address),
        el("span", { class: "muted small", text: ` trusted by ${role.trusted_by.map((p) => p.value).join(", ") || "nobody in state"}` }),
        el("span", { class: "spacer" }), worst ? badge(worst.severity, worst.severity) : "",
        badge(`reaches ${role.can_access.length}`, "read"), badge(`used by ${role.used_by.length}`, "no-op")));
      const kv = (k, v) => el("div", { class: "kv" }, el("span", { class: "k", text: k }), el("div", null, v));
      d.append(kv("Can be assumed by", role.trusted_by.length ? role.trusted_by.map((p) => p.address ? addrLink(p.address, `${p.kind}: ${p.value}`) : el("span", { class: "chip", text: `${p.kind}: ${p.value}` })) : el("span", { class: "muted", text: "no trust policy in state" })));
      d.append(kv("Policies", role.policies.map((p) => el("div", { class: "policy-line" }, badge(p.kind, p.evaluated ? "complete" : "update"),
        p.address ? addrLink(p.address) : "", p.arn ? el("code", { text: p.arn }) : "", p.note ? el("span", { class: "muted small", text: ` ${p.note}` }) : ""))));
      d.append(kv("Runs as this role", role.used_by.length ? role.used_by.map((a) => addrLink(a)) : el("span", { class: "muted", text: "nothing in this state" })));
      d.append(kv("Can access", role.can_access.length ? role.can_access.map((a) => el("div", null, addrLink(a.address), el("span", { class: "muted small", text: ` ${a.actions} · ${a.via}` }))) : el("span", { class: "muted", text: "nothing named by evaluated policies" })));
      if ((role.findings || []).length) d.append(kv("Findings", findingList(role.findings)));
      if ((role.not_evaluated || []).length) d.append(kv("Not evaluated", el("ul", null, role.not_evaluated.map((n) => el("li", { text: n })))));
      roles.append(d);
    }
    body.append(roles);
    if (iam.resource_policies.length) {
      body.append(el("section", { class: "xcard" }, el("div", { class: "xcard-head" }, el("strong", { text: `Resource policies · ${iam.resource_policies.length}` })),
        el("table", { class: "grid compact" }, el("thead", null, el("tr", null, ["Resource", "Who can access", "Findings"].map((h) => el("th", { text: h })))),
          el("tbody", null, iam.resource_policies.map((rp) => el("tr", null,
            el("td", null, addrLink(rp.address), rp.public ? badge("public", "high") : ""),
            el("td", null, rp.principals.map((p) => p.address ? addrLink(p.address, `${p.kind}: ${p.value}`) : el("span", { class: "chip", text: `${p.kind}: ${p.value}` }))),
            el("td", null, findingList(rp.findings))))))));
    }
  }

  function dynamoView(body, tables) {
    body.append(el("div", { class: "note" }, el("strong", { text: "From configuration only. " }),
      "Infraglass reads table definitions and who can use them from the state; it never reads table contents. A read-only, opt-in sample viewer is on the roadmap."));
    for (const t of tables) {
      const key = (k) => (k ? `${k.name}${k.type ? " (" + k.type + ")" : ""}` : "—");
      const flags = [
        [t.billing_mode || "billing ?", "no-op"], [t.encryption, "complete"], [t.point_in_time_recovery ? "PITR on" : "PITR off", t.point_in_time_recovery ? "complete" : "update"],
        [t.deletion_protection ? "deletion protection" : "no deletion protection", t.deletion_protection ? "complete" : "update"],
        t.ttl_attribute ? [`TTL ${t.ttl_attribute}`, "read"] : null, t.stream ? [`stream ${t.stream.view_type}`, "read"] : null,
      ].filter(Boolean);
      const card = el("section", { class: "xcard" },
        el("div", { class: "xcard-head" }, addrLink(t.address, t.name || t.address), el("span", { class: "spacer" }), flags.map(([f, c]) => badge(f, c))),
        el("div", { class: "keys" }, el("div", null, el("span", { class: "k", text: "Partition key" }), el("strong", { text: key(t.hash_key) })),
          el("div", null, el("span", { class: "k", text: "Sort key" }), el("strong", { text: key(t.range_key) }))));
      const idx = [...t.global_secondary_indexes.map((i) => ["GSI", i]), ...t.local_secondary_indexes.map((i) => ["LSI", i])];
      if (idx.length) {
        card.append(el("div", { class: "section-title", text: `Indexes · ${idx.length}` }), el("table", { class: "grid compact" },
          el("thead", null, el("tr", null, ["Index", "Kind", "Partition key", "Sort key", "Projection"].map((h) => el("th", { text: h })))),
          el("tbody", null, idx.map(([kind, i]) => el("tr", null, el("td", { text: i.name }), el("td", { text: kind }), el("td", { text: key(i.hash_key) }), el("td", { text: key(i.range_key) }),
            el("td", { text: i.projection + ((i.non_key_attributes || []).length ? ` (${i.non_key_attributes.join(", ")})` : "") }))))));
      }
      const accessList = (title, list) => el("div", null, el("div", { class: "section-title", text: `${title} · ${list.length}` }),
        list.length ? list.map((a) => el("div", { class: "policy-line" }, addrLink(a.address), el("span", { class: "muted small", text: ` ${a.actions.map((x) => x.replace("dynamodb:", "")).join(", ")} · on ${a.scope}` }))) : el("p", { class: "muted small", text: "None found in evaluated policies." }));
      card.append(el("div", { class: "two-col" }, accessList("Can read", t.readers), accessList("Can write", t.writers)));
      if (t.stream) card.append(el("div", { class: "section-title", text: "Stream consumers" }), el("div", { class: "placed" }, t.stream.consumers.length ? t.stream.consumers.map((c) => el("span", { class: "chip", text: c })) : el("span", { class: "muted small", text: "None in state" })));
      card.append(el("div", { class: "section-title", text: `Referenced by · ${t.references.length}` }), el("div", { class: "placed" }, t.references.map((a) => addrLink(a))));
      if ((t.findings || []).length) card.append(el("div", { class: "section-title", text: "Findings" }), findingList(t.findings));
      body.append(card);
    }
  }

  // ---------- sidebar ----------

  function renderSidebar() {
    const side = $("sidebar");
    side.replaceChildren();
    const s = state.snap;
    if (!s) return;
    const sum = s.summary;
    const resources = s.resources;

    side.append(card("Overview", null, el("div", { class: "stats" },
      stat(sum.resources, "resources"), stat(sum.data_sources, "data sources"),
      stat(sum.modules, sum.modules === 1 ? "module" : "modules"), stat(s.edges.length, "links"))));
    const risks = s.risks || [];
    const badChecks = (s.checks || []).filter((c) => c.status !== "pass");
    if (risks.length || (s.drift || []).length || badChecks.length) {
      const rc = card("Review first", el("span", { class: "muted", text: `${risks.length}` }));
      rc.dataset.card = "review";
      for (const r of risks.slice(0, 8)) {
        rc.append(sideRow({
          cls: "finding-row", onClick: () => { if (r.address && findResource(r.address)) select(r.address); },
          lead: el("span", { class: "dotmark" }), leadColor: `var(--${r.severity})`,
          name: [el("span", { text: r.message }), r.address ? el("span", { class: "addr", text: r.address }) : ""],
        }));
      }
      if (risks.length > 8) rc.append(el("p", { class: "muted small", text: `…and ${risks.length - 8} more` }));
      side.append(rc);
    }

    if (s.source === "plan") {
      const counts = ACTION_ORDER.map((a) => [a, resources.filter((r) => (r.action || "no-op") === a).length]).filter(([, n]) => n);
      const max = Math.max(1, ...counts.map(([, n]) => n));
      side.append(card("Plan", el("span", { class: "muted", text: planSentence(sum.actions) }),
        counts.map(([a, n]) => sideRow({
          active: state.filters.action === a, onClick: () => setFilter("action", a),
          lead: el("span", { class: `pill ${a}`, text: ACTION_BADGE[a] || "·" }), name: a, count: n, meter: [n / max, `var(--${a === "no-op" ? "muted" : a})`],
        }))));
    }

    const findings = [];
    for (const r of resources) for (const f of r.findings || []) findings.push({ ...f, address: r.address });
    findings.sort((a, b) => severityRank(b.severity) - severityRank(a.severity) || a.address.localeCompare(b.address));
    const fcard = card("Access findings", findings.length ? el("span", { class: "muted", text: `${findings.length}` }) : null);
    fcard.dataset.card = "findings";
    if (!findings.length) {
      fcard.append(el("div", { class: "ok", text: "✓ No risky policy statements found" }));
    } else {
      for (const f of findings.slice(0, 6)) {
        fcard.append(sideRow({
          cls: "finding-row", onClick: () => { state.tab = "access"; select(f.address); },
          lead: el("span", { class: `dotmark` }, ""), leadColor: `var(--${f.severity})`,
          name: [el("span", { text: f.message }), el("span", { class: "addr", text: f.address })],
        }));
      }
      fcard.append(el("label", { class: "toggle" },
        el("input", { type: "checkbox", checked: state.onlyFindings, onchange: (ev) => { state.onlyFindings = ev.target.checked; state.autoFit = true; render(); } }),
        `Show only risky resources${findings.length > 6 ? ` (${findings.length} findings)` : ""}`));
    }
    side.append(fcard);

    const cats = new Map();
    for (const r of resources) { const c = categoryOf(r); cats.set(c, (cats.get(c) || 0) + 1); }
    const catList = [...cats.entries()].sort((a, b) => b[1] - a[1]);
    const maxCat = Math.max(1, ...catList.map(([, n]) => n));
    if (catList.length) side.append(card("Services", null, catList.map(([c, n]) => sideRow({
      active: state.filters.category === c, onClick: () => setFilter("category", c),
      lead: iconBadge(c, "side-icon"), name: CATEGORY_LABEL[c], count: n, meter: [n / maxCat, catColor(c)],
    }))));

    const mods = new Map();
    for (const r of resources) { const m = moduleKey(r.module); mods.set(m, (mods.get(m) || 0) + 1); }
    if (mods.size > 1) {
      side.append(card("Modules", null, [...mods.entries()].sort((a, b) => a[0].localeCompare(b[0])).map(([m, n]) => sideRow({
        active: state.filters.module === m, onClick: () => setFilter("module", m),
        lead: el("span", { class: "side-icon", text: "▣" }), name: m ? moduleLabel(m) : "root module", count: n,
      }))));
    }

    side.append(card("Links", null,
      linkToggle("dependency", "Dependencies", "legend-line"),
      linkToggle("value", "Value references", "legend-line value"),
      linkToggle("grants", "Access (from policies)", "legend-line grants"),
      el("label", { class: "toggle" }, el("input", { type: "checkbox", checked: state.hideData, onchange: (ev) => { state.hideData = ev.target.checked; state.autoFit = true; render(); } }), "Hide data sources")));
  }

  function card(title, extra, ...children) {
    return el("section", { class: "card" }, el("h3", null, title, extra), ...children);
  }

  function stat(n, label) {
    return el("div", { class: "stat" }, el("span", { class: "n", text: n }), el("span", { class: "l", text: label }));
  }

  function sideRow({ active, onClick, lead, leadColor, name, count, meter, cls }) {
    const row = el("button", { type: "button", class: `side-row${active ? " active" : ""}${cls ? " " + cls : ""}`, onclick: onClick, "aria-pressed": active ? "true" : "false" });
    if (leadColor) lead.style.background = leadColor;
    row.append(lead, el("span", { class: "name" }, name));
    if (meter) {
      const bar = el("span");
      bar.style.width = `${Math.round(meter[0] * 100)}%`;
      bar.style.background = meter[1];
      row.append(el("span", { class: "meter" }, bar));
    }
    if (count !== undefined) row.append(el("span", { class: "count", text: count }));
    return row;
  }

  function linkToggle(kind, label, lineClass) {
    return el("label", { class: "toggle" },
      el("input", { type: "checkbox", checked: state.edgeKinds[kind], onchange: (ev) => { state.edgeKinds[kind] = ev.target.checked; renderGraph(); } }),
      el("span", { class: lineClass }), label);
  }

  function planSentence(actions) {
    const a = actions || {};
    const add = (a.create || 0) + (a.replace || 0), change = a.update || 0, destroy = (a.delete || 0) + (a.replace || 0);
    return `+${add} ~${change} −${destroy}`;
  }

  // ---------- filters bar ----------

  function renderFilters() {
    const bar = $("filters");
    bar.replaceChildren();
    const f = state.filters;
    const chips = [];
    const chip = (label, onClear) => el("span", { class: "fchip" }, label, el("button", { type: "button", "aria-label": `Remove ${label}`, text: "×", onclick: onClear }));
    if (f.category) chips.push(chip(`Service: ${CATEGORY_LABEL[f.category]}`, () => setFilter("category", f.category)));
    if (f.module !== null) chips.push(chip(`Module: ${f.module ? moduleLabel(f.module) : "root"}`, () => setFilter("module", f.module)));
    if (f.action) chips.push(chip(`Plan: ${f.action}`, () => setFilter("action", f.action)));
    if (state.onlyFindings) chips.push(chip("Only risky resources", () => { state.onlyFindings = false; render(); }));
    if (chips.length > 1) chips.push(el("span", { class: "fchip clear", text: "Clear all", onclick: clearFilters }));
    bar.append(...chips);
    bar.hidden = !chips.length || state.view === "runs" || state.view === "explore";
  }

  function clearFilters() {
    state.filters = { category: null, module: null, action: null };
    state.onlyFindings = false;
    state.search = "";
    $("search").value = "";
    state.autoFit = true;
    render();
  }

  // ---------- panel ----------

  function select(addr) {
    state.selected = addr;
    if (addr) history.replaceState(null, "", "#" + encodeURIComponent(addr));
    else history.replaceState(null, "", location.pathname);
    if (!addr) state.tab = state.tab === "access" ? "overview" : state.tab;
    render();
    if (addr && state.view === "graph" && state.layout) {
      const n = state.layout.nodes.get(addr);
      if (n) {
        const box = $("graph").getBoundingClientRect();
        const { x, y, k } = state.transform;
        const sx = n.x * k + x, sy = n.y * k + y;
        if (sx < 0 || sy < 0 || sx > box.width - NODE_W * k || sy > box.height - NODE_H * k) centreOn(addr);
      }
    }
  }

  function findResource(addr) {
    return state.byAddr.get(addr) || ghostResources().find((g) => g.address === addr);
  }

  function renderPanel() {
    const panel = $("panel");
    const r = state.selected && findResource(state.selected);
    if (!r) { panel.hidden = true; return; }
    panel.hidden = false;
    const cat = categoryOf(r);
    const icon = $("panel-icon");
    icon.replaceChildren();
    icon.style.background = `color-mix(in srgb, ${catColor(cat)} 16%, transparent)`;
    const ic = iconFor(cat, 20);
    ic.style.stroke = catColor(cat);
    icon.append(ic);
    $("panel-type").textContent = [CATEGORY_LABEL[cat], r.mode === "data" ? "data source" : null, r.type].filter(Boolean).join(" · ");
    $("panel-title").textContent = r.address;
    const findings = (r.findings || []).length;
    const counts = { access: findings || (r.policies || []).length, activity: liveStatus(r.address) ? 1 : 0 };
    for (const b of $("tabs").querySelectorAll("button")) {
      b.setAttribute("aria-selected", String(b.dataset.tab === state.tab));
      const n = counts[b.dataset.tab];
      const label = b.dataset.tab[0].toUpperCase() + b.dataset.tab.slice(1);
      b.replaceChildren(label, n ? el("span", { class: `count${b.dataset.tab === "access" && worstFinding(r) === "high" ? " high" : ""}`, text: n }) : "");
    }
    const body = $("panel-body");
    // Keep the reader's place when the panel refreshes during a run.
    const scroll = body.scrollTop, sameResource = body.dataset.address === r.address;
    body.dataset.address = r.address;
    body.replaceChildren();
    if (sameResource) requestAnimationFrame(() => { body.scrollTop = scroll; });
    const tabContent = { overview, attributes, access, activity }[state.tab] || overview;
    body.append(...tabContent(r));
  }

  function facts(list) {
    return el("dl", { class: "facts" }, list.flatMap(([k, v]) => [el("dt", { text: k }), el("dd", { text: v })]));
  }

  function overview(r) {
    const st = liveStatus(r.address);
    const rows = [["Type", r.type], ["Provider", r.provider || "—"], ["Module", r.module || "root"]];
    if (r.action) rows.push(["Plan", r.action + (r.action_reason ? ` (${r.action_reason.replace(/_/g, " ")})` : "")]);
    if (r.tainted) rows.push(["Tainted", "yes: Terraform will replace it on the next apply"]);
    if (st) rows.push(["Live", `${st.phase}${st.elapsed_seconds ? " · " + fmtDuration(st.elapsed_seconds) : ""}`]);
    if (r.ghost) rows.push(["Note", "Not in the loaded state yet. It appears in full once the run finishes."]);
    const out = [facts(rows)];
    if (r.has_console && !STATIC) {
      out.push(el("p", null, el("a", { class: "external", href: `/console?address=${encodeURIComponent(r.address)}`, target: "_blank", rel: "noopener noreferrer", text: "Open in the AWS console ↗" })));
    }
    if ((r.changes || []).length) out.push(...changesSection(r));
    out.push(...blastSection(r));
    const drift = (state.snap.drift || []).find((d) => d.address === r.address);
    if (drift) {
      out.push(el("div", { class: "section-title", text: `Changed outside Terraform · ${drift.changes ? drift.changes.length : 0}` }));
      out.push(el("p", { class: "muted small", text: "Terraform found these differences while refreshing. Applying this plan will put the resource back as configured." }));
      if ((drift.changes || []).length) out.push(...changesSection({ changes: drift.changes }).slice(1));
    }
    const checks = (state.snap.checks || []).filter((c) => c.address === r.address);
    for (const c of checks) {
      out.push(el("div", { class: "section-title", text: "Conditions" }));
      out.push(el("div", { class: "finding" }, el("span", { class: `pill ${c.status === "pass" ? "complete" : c.status === "unknown" ? "low" : "high"}`, text: c.status }),
        el("span", { text: (c.problems || []).join("; ") || "All preconditions and postconditions hold." })));
    }
    const groups = [
      ["Depends on", (e) => e.from === r.address && edgeClass(e) !== "grants", (e) => e.to],
      ["Used by", (e) => e.to === r.address && edgeClass(e) !== "grants", (e) => e.from],
      ["Can access", (e) => e.from === r.address && e.kinds.includes("grants"), (e) => e.to],
      ["Can be accessed by", (e) => e.to === r.address && e.kinds.includes("grants"), (e) => e.from],
    ];
    for (const [title, test, other] of groups) {
      const list = (state.snap.edges || []).filter(test);
      if (!list.length) continue;
      out.push(el("div", { class: "section-title", text: `${title} · ${list.length}` }));
      out.push(el("ul", { class: "links" }, list.map((e) => {
        const target = findResource(other(e));
        return el("li", null,
          target ? iconBadge(categoryOf(target), "side-icon") : "",
          el("button", { type: "button", class: "linkish", text: other(e), onclick: () => select(other(e)) }),
          el("span", { class: "kind", text: e.label || e.kinds.join(", ").replace("_", " ") }));
      })));
    }
    return out;
  }

  function blastSection(r) {
    if (r.ghost || !state.snap) return [];
    const { down, up } = blastRadius(r.address);
    const direct = [...down.entries()].filter(([, d]) => d === 1).length;
    const title = down.size ? `Blast radius · ${down.size} depend on it (${direct} directly)` : "Blast radius · nothing depends on it";
    const out = [el("div", { class: "section-title", text: title })];
    const active = state.blast === r.address;
    out.push(el("p", { class: "muted small" },
      down.size ? `Changing or deleting ${r.type} can affect these resources. ` : "",
      up.size ? `It depends on ${up.size} resource${up.size === 1 ? "" : "s"}. ` : "",
      el("button", { type: "button", class: "btn", text: active ? "Clear highlight" : "Show on graph", onclick: () => { state.blast = active ? null : r.address; if (state.view !== "graph") setView("graph"); else render(); } })));
    const list = [...down.entries()].sort((a, b) => a[1] - b[1] || a[0].localeCompare(b[0])).slice(0, 25);
    if (list.length) {
      out.push(el("ul", { class: "links" }, list.map(([addr, depth]) => {
        const target = findResource(addr);
        return el("li", null, target ? iconBadge(categoryOf(target), "side-icon") : "",
          el("button", { type: "button", class: "linkish", text: addr, onclick: () => select(addr) }),
          el("span", { class: "kind", text: depth === 1 ? "direct" : `${depth} steps away` }),
          target && target.action && target.action !== "no-op" ? el("span", { class: `pill ${target.action}`, text: target.action }) : "");
      })));
    }
    return out;
  }

  function changesSection(r) {
    const forced = r.changes.filter((c) => c.forces_replacement).length;
    const title = `Changes · ${r.changes.length}${r.changes_truncated ? ` (+${r.changes_truncated} more)` : ""}${forced ? ` · ${forced} force replacement` : ""}`;
    const show = (v) => (v === undefined ? "" : typeof v === "string" ? v : JSON.stringify(v));
    return [el("div", { class: "section-title", text: title }), el("div", { class: "changes" }, r.changes.map((c) =>
      el("div", { class: `change ${c.kind}` },
        el("div", { class: "change-path" }, el("span", { text: c.path }), c.forces_replacement ? el("span", { class: "pill replace", text: "forces replacement" }) : ""),
        el("div", { class: "change-values" },
          c.kind !== "add" ? el("span", { class: "before", text: show(c.before) }) : "",
          c.kind === "update" ? el("span", { class: "arrow-sep", text: "→" }) : "",
          c.kind !== "remove" ? el("span", { class: "after", text: show(c.after) }) : ""))))];
  }

  function attributes(r) {
    if (r.values === null || r.values === undefined) return [el("p", { class: "muted", text: "No attributes to show." })];
    const filter = el("input", { class: "filter", type: "search", placeholder: "Filter attributes", "aria-label": "Filter attributes" });
    const tree = el("div", { class: "tree" });
    const copy = el("button", { type: "button", class: "btn", text: "Copy JSON", onclick: async () => {
      try { await navigator.clipboard.writeText(JSON.stringify(r.values, null, 2)); copy.textContent = "Copied"; } catch { copy.textContent = "Copy failed"; }
      setTimeout(() => { copy.textContent = "Copy JSON"; }, 1500);
    } });
    const draw = () => tree.replaceChildren(...jsonTree(r.values, filter.value.trim().toLowerCase()));
    filter.addEventListener("input", draw);
    draw();
    return [el("div", { class: "row-tools" }, filter, copy), tree];
  }

  function jsonTree(value, q, depth = 0) {
    if (value === null || typeof value !== "object") return [leaf(null, value, q)];
    const entries = Array.isArray(value) ? value.map((v, i) => [i, v]) : Object.entries(value).sort(([a], [b]) => a.localeCompare(b));
    const out = [];
    for (const [k, v] of entries) {
      if (q && !subtreeMatches(k, v, q)) continue;
      if (v !== null && typeof v === "object") {
        const size = Array.isArray(v) ? v.length : Object.keys(v).length;
        const details = el("details", { open: depth < 1 || !!q || size <= 3 },
          el("summary", null, el("span", { class: "k", text: k }), el("span", { class: "z", text: Array.isArray(v) ? ` [${size}]` : ` {${size}}` })));
        details.append(...jsonTree(v, q, depth + 1));
        out.push(details);
      } else {
        out.push(leaf(k, v, q));
      }
    }
    if (!out.length) out.push(el("div", { class: "row z", text: Array.isArray(value) ? "[]" : "{}" }));
    return out;
  }

  function subtreeMatches(k, v, q) {
    if (String(k).toLowerCase().includes(q)) return true;
    if (v !== null && typeof v === "object") return Object.entries(v).some(([kk, vv]) => subtreeMatches(kk, vv, q));
    return String(v).toLowerCase().includes(q);
  }

  function leaf(k, v, q) {
    let cls = "s", text;
    if (v === null) { cls = "z"; text = "null"; }
    else if (typeof v === "number") { cls = "n"; text = String(v); }
    else if (typeof v === "boolean") { cls = "b"; text = String(v); }
    else if (PLACEHOLDERS.includes(v)) { cls = "ph"; text = v; }
    else text = prettyJSONString(v) || JSON.stringify(v);
    const row = el("div", { class: "row" });
    if (k !== null) row.append(el("span", { class: "k", text: `${k}: ` }));
    row.append(markText(text, q, cls));
    return row;
  }

  function prettyJSONString(s) {
    if (typeof s !== "string" || s.length < 2 || (s[0] !== "{" && s[0] !== "[")) return null;
    try { return JSON.stringify(JSON.parse(s), null, 2); } catch { return null; }
  }

  function markText(text, q, cls) {
    const span = el("span", { class: cls });
    if (!q) { span.textContent = text; return span; }
    const lower = text.toLowerCase();
    let i = 0;
    for (;;) {
      const j = lower.indexOf(q, i);
      if (j < 0) { span.append(text.slice(i)); break; }
      span.append(text.slice(i, j), el("mark", { text: text.slice(j, j + q.length) }));
      i = j + q.length;
    }
    return span;
  }

  function access(r) {
    const out = [];
    const findings = (r.findings || []).slice().sort((a, b) => severityRank(b.severity) - severityRank(a.severity));
    if (findings.length) {
      out.push(el("div", { class: "section-title", text: `Findings · ${findings.length}` }));
      for (const f of findings) {
        out.push(el("div", { class: "finding" },
          el("span", { class: `pill ${f.severity}`, text: f.severity }),
          el("span", { text: f.message }),
          el("span", { class: "where", text: `${f.path} · statement ${f.statement + 1}${f.sid ? ` (${f.sid})` : ""}` })));
      }
    }
    const reach = (state.snap.edges || []).filter((e) => e.kinds.includes("grants") && (e.from === r.address || e.to === r.address));
    if (reach.length) {
      out.push(el("div", { class: "section-title", text: "Who can access what" }));
      out.push(el("ul", { class: "links" }, reach.map((e) => {
        const outgoing = e.from === r.address;
        const other = outgoing ? e.to : e.from;
        return el("li", null,
          el("span", { class: "muted small", text: outgoing ? "can access" : "accessed by" }),
          el("button", { type: "button", class: "linkish", text: other, onclick: () => select(other) }),
          e.label ? el("span", { class: "kind", text: e.label }) : "");
      })));
    }
    const policies = r.policies || [];
    if (policies.length) out.push(el("div", { class: "section-title", text: `Policies · ${policies.length}` }));
    for (const doc of policies) {
      const box = el("div", { class: "policy" },
        el("div", { class: "policy-head" }, el("span", { text: doc.path }), el("span", { class: "muted", text: doc.kind })));
      if ((doc.not_evaluated || []).length) {
        box.append(el("div", { class: "not-evaluated" },
          el("strong", { text: "Not evaluated" }),
          el("ul", null, doc.not_evaluated.map((n) => el("li", { text: n })))));
      }
      doc.statements.forEach((st, i) => {
        const rows = [];
        const add = (label, v) => {
          if (v && (Array.isArray(v) ? v.length : Object.keys(v).length)) rows.push(el("dt", { text: label }), el("dd", { text: Array.isArray(v) ? v.join("\n") : formatPrincipals(v) }));
        };
        add("Action", st.actions); add("NotAction", st.not_actions);
        add("Resource", st.resources); add("NotResource", st.not_resources);
        add("Principal", st.principals); add("NotPrincipal", st.not_principals);
        if (st.condition) rows.push(el("dt", { text: "Condition" }), el("dd", { text: JSON.stringify(st.condition, null, 1) }));
        box.append(el("div", { class: "stmt" },
          el("span", { class: `effect ${st.effect}`, text: st.effect || "?" }),
          el("span", { class: "muted", text: `  #${i + 1}${st.sid ? " · " + st.sid : ""}` }),
          el("dl", null, rows)));
      });
      out.push(box);
    }
    if (!out.length) out.push(el("p", { class: "muted", text: "No policy documents in this resource's attributes." }));
    return out;
  }

  function formatPrincipals(p) {
    return Object.entries(p).map(([k, v]) => `${k}: ${v.join(", ")}`).join("\n");
  }

  function activity(r) {
    const st = liveStatus(r.address);
    if (!st) {
      return [el("p", { class: "muted", text: state.info && state.info.live ? "This resource isn't part of the selected run." : "Start the viewer without --no-live to watch applies." })];
    }
    const rows = [["Phase", st.phase]];
    if (st.action) rows.push(["Action", st.action + (st.reason ? ` (${st.reason.replace(/_/g, " ")})` : "")]);
    if (st.elapsed_seconds) rows.push(["Elapsed", fmtDuration(st.elapsed_seconds)]);
    if (st.id_value) rows.push([st.id_key || "ID", st.id_value]);
    if (st.started) rows.push(["Started", new Date(st.started).toLocaleTimeString()]);
    if (st.ended) rows.push(["Ended", new Date(st.ended).toLocaleTimeString()]);
    const out = [facts(rows)];
    if ((st.errors || []).length) {
      out.push(el("div", { class: "section-title", text: "Errors" }));
      out.push(el("div", { class: "log-lines" }, st.errors.map((e) => el("div", { class: "error", text: e }))));
    }
    if ((st.messages || []).length) {
      out.push(el("div", { class: "section-title", text: "Messages" }));
      out.push(el("div", { class: "log-lines" }, st.messages.map((m) => el("div", { text: m }))));
    }
    if ((st.output || []).length) {
      out.push(el("div", { class: "section-title", text: "Provisioner output" }));
      out.push(el("div", { class: "log-lines" }, st.output.map((m) => el("div", { text: m }))));
    } else if (state.run && state.run.output_omitted) {
      out.push(el("p", { class: "muted small", text: "Provisioner output and diagnostic messages were left out of this report. Export with --include-run-output to keep them." }));
    }
    return out;
  }

  // ---------- header, footer, toasts ----------

  function renderHeader() {
    const s = state.snap;
    const source = $("source");
    source.replaceChildren();
    if (!s) return;
    source.append(
      state.info.static ? el("span", { class: "tag static", title: state.info.generated ? `Made ${new Date(state.info.generated).toLocaleString()}` : "", text: state.info.static }) : "",
      el("span", { class: `tag ${s.source}`, text: s.source }),
      el("span", { class: "label", text: s.label || state.info.label, title: s.label || state.info.label }),
      s.terraform_version ? el("span", { class: "tfv", text: `Terraform ${s.terraform_version}` }) : "",
      state.info.masked ? el("span", { class: "tag masked", title: "AWS account IDs are masked. Start with --show-account-ids to show them.", text: "IDs masked" }) : "");
    const notes = $("notes");
    // With nothing to show, the page's own empty message says so; the notes would repeat it.
    const nothing = !s.resources.length && !ghostResources().length;
    const all = (nothing ? [] : s.notes || []).concat(s.error ? [`Reload failed: ${s.error}. Showing the last good snapshot.`] : []);
    notes.hidden = !all.length;
    notes.replaceChildren(...all.map((n) => el("p", { text: n })));
    $("reload").disabled = !state.info.reloadable;
  }

  function statusTitle(status) {
    return { running: "Running", succeeded: "Succeeded", failed: "Failed", planned: "Planned", unsupported: "Unsupported stream" }[status] || status;
  }

  function renderLive() {
    const footer = $("live");
    footer.hidden = !(state.info && state.info.live);
    if (footer.hidden) return;
    const select = $("runs");
    select.replaceChildren(el("option", { value: "latest", text: "Follow the latest run" }),
      ...state.runs.slice().reverse().map((r) => el("option", { value: r.id, text: runLabel(r) })));
    select.value = state.runChoice;
    const run = state.run;
    const dot = $("live-dot"), title = $("live-title"), sub = $("live-sub"), bar = $("progress-bar");
    // Before any run there's nothing to measure, pick or read: just say how to record one.
    footer.classList.toggle("idle", !run);
    if (!run) {
      dot.className = "dot";
      // The demo pauses between replays of its apply.
      const replaying = STATIC && STATIC.payload && STATIC.payload.frames.length;
      title.textContent = replaying ? "About to apply this plan" : "No runs yet";
      sub.textContent = replaying ? " · the demo replays the apply from the start"
        : state.info.live_error ? ` · ${state.info.live_error}` : " · to watch an apply here: terraform apply -json tfplan | infraglass record";
      $("log").hidden = true;
      sub.title = state.info.live_path || "";
      bar.style.width = "0";
      $("live-counts").textContent = "";
      renderLog(null);
      return;
    }
    dot.className = `dot ${run.status}`;
    title.textContent = statusTitle(run.status);
    const p = progressOf(run);
    const started = run.started ? new Date(run.started) : null;
    const updated = run.updated ? new Date(run.updated) : null;
    const elapsed = started && updated ? (updated - started) / 1000 : 0;
    sub.textContent = ` · ${run.operation || "apply"}${elapsed ? " · " + fmtDuration(elapsed) : ""}${started ? " · " + started.toLocaleTimeString() : ""}`;
    sub.title = run.file || "";
    bar.style.width = p.total ? `${Math.round((p.done / p.total) * 100)}%` : run.status === "succeeded" ? "100%" : "0";
    $("progress").classList.toggle("failed", run.status === "failed");
    const parts = [`${p.done}/${p.total} done`];
    if (p.applying) parts.push(`${p.applying} in progress`);
    if (p.errored) parts.push(`${p.errored} failed`);
    if (run.summary) parts.push(`+${run.summary.add} ~${run.summary.change} −${run.summary.remove}`);
    $("live-counts").textContent = parts.join(" · ");
    renderLog(run);
  }

  function runLabel(r) {
    const when = r.started ? new Date(r.started).toLocaleString() : r.id;
    const icon = { running: "●", succeeded: "✓", failed: "✕", planned: "◌" }[r.status] || "·";
    return `${icon} ${when} · ${r.operation || r.status}`;
  }

  function progressOf(run) {
    const p = { done: 0, total: 0, applying: 0, errored: 0 };
    for (const st of Object.values(run.resources || {})) {
      if (isNoop(st.action) || st.phase === "unchanged") continue;
      p.total++;
      if (st.phase === "complete") p.done++;
      if (st.phase === "applying") p.applying++;
      if (st.phase === "errored") p.errored++;
    }
    return p;
  }

  function renderLog(run) {
    const log = $("log");
    if (log.hidden) return;
    if (!run) {
      log.replaceChildren(el("div", { class: "muted", text: "Pipe a run into infraglass record to see its log here." }));
      return;
    }
    const atBottom = log.scrollTop + log.clientHeight >= log.scrollHeight - 20;
    log.replaceChildren(el("div", { class: "log-lines" }, (run.log || []).map((l) =>
      el("div", { class: l.level === "error" ? "error" : l.level === "warn" ? "warn" : "", text: l.text }))));
    for (const d of run.diagnostics || []) {
      log.append(el("div", { class: `log-lines ${d.severity === "error" ? "error" : "warn"}`, text: `${d.severity}: ${d.summary}${d.detail ? "\n" + d.detail : ""}` }));
    }
    if (atBottom) log.scrollTop = log.scrollHeight;
  }

  // Notices stay few and short: the same message again bumps a count instead of stacking, at
  // most three show at once, and a click dismisses one.
  const MAX_TOASTS = 3;
  function toast(text, kind) {
    const box = $("toasts");
    const dismiss = (t) => { clearTimeout(t.timer); t.remove(); };
    const same = [...box.children].find((t) => t.dataset.text === text);
    if (same) {
      const n = Number(same.dataset.count || 1) + 1;
      same.dataset.count = n;
      same.querySelector(".count").textContent = `×${n}`;
      clearTimeout(same.timer);
      same.timer = setTimeout(() => dismiss(same), 5000);
      return;
    }
    const t = el("div", { class: `toast ${kind || ""}`, role: "status", title: "Dismiss", onclick: () => dismiss(t) },
      el("span", { class: `dot ${kind || ""}` }), el("span", { text }), el("span", { class: "count" }));
    t.dataset.text = text;
    box.append(t);
    t.timer = setTimeout(() => dismiss(t), 5000);
    while (box.children.length > MAX_TOASTS) dismiss(box.firstElementChild);
  }

  function noteRunChanges(runs) {
    // Runs that already existed when the page opened are history, not news.
    const first = !state.runsSeen;
    state.runsSeen = true;
    for (const r of runs) {
      const before = state.runStatus.get(r.id);
      state.runStatus.set(r.id, r.status);
      // Runs that finished while the page was hidden are in the footer; no backlog of notices.
      if (first || before === r.status || document.hidden) continue;
      const summary = r.summary ? ` (+${r.summary.add} ~${r.summary.change} −${r.summary.remove})` : "";
      if (before === undefined && r.status === "running") toast(`A Terraform ${r.operation || "run"} started`, "running");
      else if (r.status === "succeeded") toast(`Terraform ${r.operation || "apply"} succeeded${summary}`, "succeeded");
      else if (r.status === "failed") toast(`Terraform ${r.operation || "apply"} failed`, "failed");
    }
  }

  // ---------- data flow ----------

  function render() {
    renderHeader();
    renderSidebar();
    renderFilters();
    if (state.view === "graph") {
      renderGraph();
      renderMinimap();
      if (state.autoFit) fit();
    } else if (state.view === "table") {
      renderTable();
    } else if (state.view === "explore") {
      renderExplore();
    } else {
      renderRuns();
    }
    renderPanel();
    renderLive();
  }

  function setSnapshot(snap) {
    snap.resources = snap.resources || [];
    snap.edges = snap.edges || [];
    snap.summary = snap.summary || {};
    for (const k of ["actions", "findings", "types", "edges"]) snap.summary[k] = snap.summary[k] || {};
    state.snap = snap;
    state.byAddr = new Map(snap.resources.map((r) => [r.address, r]));
    if (state.selected && !findResource(state.selected)) state.selected = null;
  }

  async function loadSnapshot(reload) {
    try {
      const snap = await api(`/api/snapshot${reload ? "?reload=1" : ""}`);
      const first = !state.snap;
      setSnapshot(snap);
      if (first && snap.resources.length > BIG_GRAPH) setView("table", false);
      let linked = null;
      if (first) {
        const hash = decodeURIComponent(location.hash.slice(1));
        if (hash && findResource(hash)) linked = state.selected = hash;
      }
      render();
      // A shared link to a resource opens on that resource, readable.
      if (linked && state.view === "graph") requestAnimationFrame(() => centreOn(linked));
      if (first) maybeOfferTour();
      if (reload) toast(`Reloaded ${snap.resources.length} resources`);
    } catch (err) {
      showError(err);
    }
  }

  async function refreshRuns() {
    try {
      const data = await api("/api/runs");
      state.runs = data.runs || [];
      noteRunChanges(state.runs);
      if (!state.runs.length) { state.run = null; renderLive(); if (state.view === "runs") renderRuns(); return; }
      const id = state.runChoice === "latest" ? "latest" : state.runChoice;
      const before = state.run ? state.run.status : null;
      state.run = await api(`/api/runs/${encodeURIComponent(id)}`);
      const finished = before === "running" && state.run.status !== "running";
      if (finished && state.info.reloadable && state.runChoice === "latest") {
        await loadSnapshot(true);
        return;
      }
      // A run's progress only changes nodes' status: update them in place, so hover, highlights,
      // tooltips and the "applying" animation carry on instead of restarting every step.
      if (state.view === "graph") { if (!patchGraph()) renderGraph(); renderMinimap(); } else if (state.view === "table") renderTable(); else if (state.view === "runs" && !document.activeElement.closest(".log-tools")) renderRuns();
      renderPanel();
      renderLive();
    } catch (err) {
      showError(err);
    }
  }

  function connectEvents() {
    if (STATIC) { playFrames(); return; }
    let timer = null;
    const es = new EventSource("/api/events");
    es.addEventListener("runs", () => {
      clearTimeout(timer);
      timer = setTimeout(refreshRuns, 100);
    });
  }

  function showError(err) {
    const notes = $("notes");
    notes.hidden = false;
    notes.replaceChildren(el("p", { text: String(err.message || err) }));
  }

  function setView(view, draw = true) {
    state.view = view;
    for (const b of document.querySelectorAll(".seg button")) b.setAttribute("aria-pressed", String(b.dataset.view === view));
    $("graph-view").hidden = view !== "graph";
    $("table-view").hidden = view !== "table";
    $("explore-view").hidden = view !== "explore";
    $("runs-view").hidden = view !== "runs";
    $("export").disabled = view !== "graph";
    if (draw) { state.autoFit = true; render(); }
  }

  function toggleSidebar(force, remember = true) {
    const side = $("sidebar");
    const open = force === undefined ? side.classList.contains("collapsed") : force;
    side.classList.toggle("collapsed", !open);
    $("sidebar-toggle").setAttribute("aria-expanded", String(open));
    if (!remember) return;
    try { localStorage.setItem("infraglass.sidebar", open ? "open" : "closed"); } catch { /* private mode */ }
  }

  // ---------- export ----------

  const STYLE_PROPS = ["fill", "fill-opacity", "stroke", "stroke-width", "stroke-dasharray", "opacity", "font-size", "font-weight", "font-family", "text-decoration"];

  function exportSVG() {
    const src = $("graph");
    if (!state.layout) return;
    const clone = src.cloneNode(true);
    const a = src.querySelectorAll("*"), b = clone.querySelectorAll("*");
    for (let i = 0; i < a.length; i++) {
      const cs = getComputedStyle(a[i]);
      b[i].setAttribute("style", STYLE_PROPS.map((p) => `${p}:${cs.getPropertyValue(p)}`).join(";"));
      b[i].removeAttribute("class");
      b[i].removeAttribute("tabindex");
    }
    clone.querySelector("#viewport").setAttribute("transform", "translate(24,24)");
    const w = state.layout.width + 48, h = state.layout.height + 96;
    clone.setAttribute("xmlns", SVG_NS);
    clone.setAttribute("viewBox", `0 0 ${w} ${h}`);
    clone.setAttribute("width", w);
    clone.setAttribute("height", h);
    const bg = document.createElementNS(SVG_NS, "rect");
    bg.setAttribute("width", "100%");
    bg.setAttribute("height", "100%");
    bg.setAttribute("fill", getComputedStyle($("graph-view")).backgroundColor);
    clone.insertBefore(bg, clone.firstChild);
    const blob = new Blob([new XMLSerializer().serializeToString(clone)], { type: "image/svg+xml" });
    const url = URL.createObjectURL(blob);
    const link = el("a", { href: url, download: `${(state.snap.label || "infraglass").replace(/[^\w.-]+/g, "-")}.svg` });
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  // ---------- wiring ----------

  // ---------- guide ----------
  // A short tour for someone new: each step highlights one part of the page and says what it's
  // for. Steps that point at something this page doesn't show (no live runs, a hidden sidebar)
  // are skipped or shown without a highlight. A first visit gets a prompt, once per browser.

  const TOUR_KEY = "infraglass.tour";
  const tour = { steps: [], i: 0, viewBefore: null, sidebarBefore: true };

  // tourExamples picks real examples from what's loaded, so the guide can explain an actual
  // finding, role and resource policy instead of describing them in general.
  function tourExamples() {
    const snap = state.snap || {};
    const findings = [];
    for (const r of snap.resources || []) for (const f of r.findings || []) findings.push({ ...f, address: r.address });
    findings.sort((x, y) => severityRank(y.severity) - severityRank(x.severity) || x.address.localeCompare(y.address));
    const iam = (snap.insights || {}).iam;
    const roles = iam ? iam.roles : [];
    // The best example shows the whole chain: who assumes it, what runs as it, what it reaches.
    const score = (r) => Math.min(r.can_access.length, 3) * 3 + (r.used_by.length ? 3 : 0) + (r.trusted_by.length ? 2 : 0) + ((r.findings || []).length ? 2 : 0);
    let role = null;
    for (const r of roles) if (!role || score(r) > score(role)) role = r;
    const rps = iam ? iam.resource_policies : [];
    return { finding: findings[0], findings: findings.length, role, roleIndex: roles.indexOf(role), rp: rps.find((p) => p.public) || rps[0] };
  }

  const short = (addr) => addr.split(".").slice(-2).join(".");
  const list = (xs, n = 3) => (xs.length > n ? `${xs.slice(0, n).join(", ")} and ${xs.length - n} more` : xs.join(", ").replace(/, ([^,]*)$/, " and $1"));

  function exploreIAM() {
    state.exploreTab = "iam";
    if (state.view === "explore") renderExplore();
  }

  function tourSteps() {
    const demo = state.info && state.info.static === "demo";
    const plan = state.snap && state.snap.source === "plan";
    const ex = tourExamples();
    const steps = [
      { title: "What Infraglass answers", text: [demo ? "This demo is a pull request against a sample AWS stack, every ID made up, and its apply playing. " : "",
        "Before you apply a Terraform change, it answers: is this change safe, which IAM policies give away too much, who can assume each role and what it reaches, and what breaks if a resource goes. This guide shows each answer on the stack in front of you."] },
      { target: "#source", title: "Get it for your project", text: ["In your Terraform directory:",
        { cmd: "terraform plan -out=tfplan\ninfraglass serve --plan-file tfplan" },
        "For what's already deployed, run infraglass serve. It reads Terraform's own JSON, changes nothing, and nothing leaves your machine."] },
      { sidebar: true, target: '[data-card="review"]', fallback: "#sidebar", title: "Is this change safe to apply?", text: [
        "Review first ranks what a plan puts at risk: databases and buckets replaced or deleted, resources other things depend on, failed checks and drift.",
        plan ? " Click a row to see the resource." : " It appears when you open a plan; this page shows a deployed state, so it isn't here."] },
    ];
    if (ex.finding) {
      const f = ex.finding;
      steps.push({ sidebar: true, target: '[data-card="findings"]', fallback: "#sidebar", title: "Access findings: policies that give away too much", text: [
        `Infraglass reads every IAM policy in the ${plan ? "plan" : "state"}, statement by statement, and lists the risky ones, worst first. ${ex.findings > 1 ? `There are ${ex.findings} here. ` : ""}The top one:`,
        { cmd: `${f.severity.toUpperCase()}  ${f.message}\n${f.address}` },
        `It's ${f.severity} because ${findingWhy(f)}. Click a row to open the resource on its Access tab, with the exact statement highlighted.`] });
    } else {
      steps.push({ sidebar: true, target: '[data-card="findings"]', fallback: "#sidebar", title: "Access findings", text: [
        "Infraglass reads every IAM policy statement by statement and lists the risky ones here: admin access, wildcards on every resource, anyone allowed in, and ports open to the internet. None were found in what's loaded."] });
    }
    if (ex.role) {
      const r = ex.role;
      const who = r.trusted_by.map((p) => `${p.kind === "Service" ? "the service" : p.kind} ${p.value}`);
      const reach = r.can_access.map((c) => `${short(c.address)} (${c.actions})`);
      steps.push({ view: "explore", prepare: exploreIAM, role: ex.roleIndex, target: "#explore-view details.role", title: "IAM roles: who gets in, and what they reach", text: [
        `Identity and access lists every role. Take ${r.name || short(r.address)}:`,
        { cmd: [`Assumed by  ${who.length ? list(who) : "nobody in this state"}`,
          `Runs        ${r.used_by.length ? list(r.used_by.map(short)) : "nothing in this state"}`,
          `Can reach   ${reach.length ? list(reach, 2) : "nothing named by its policies"}`].join("\n") },
        "So anything that can assume the role, or runs as it, can do all of that. It shows what the policies say; it doesn't evaluate SCPs, permission boundaries or conditions."] });
    }
    if (ex.rp) {
      const p = ex.rp;
      steps.push({ view: "explore", prepare: exploreIAM, target: "#explore-view .xcard:last-child", title: "Resource policies: who can reach your data", text: [
        "Buckets, queues, keys and topics carry their own policies, which let principals in from outside the role list. For example:",
        { cmd: `${short(p.address)}${p.public ? "  PUBLIC" : ""}\nAllows  ${list(p.principals.map((x) => (x.kind === "*" ? "anyone (*)" : `${x.kind} ${x.value}`)))}` },
        p.public ? "Public means any AWS account, or anyone at all, matches the policy." : "Each principal is linked to its resource when it's in the same state."] });
    }
    steps.push(
      { view: "graph", target: "#graph-view", title: "What breaks if this goes?", text: [
        "Click any resource for its blast radius: everything that depends on it, directly or not, plus its settings and policies. Pinch or scroll to zoom."] },
      { view: "graph", target: "#export", title: "Block risky changes in CI", text: ["Add this to a pipeline. It exits 3 when a gate fails, and writes a comment for the pull request:",
        { cmd: "infraglass check --plan-file tfplan \\\n  --fail-on high-finding,delete \\\n  --markdown summary.md" },
        "To share a review, infraglass export makes a one-file HTML report."] },
      { view: "runs", target: "#runs-view", title: "Watch an apply", text: ["Pipe an apply into Infraglass to see each resource build live, with a searchable log:",
        { cmd: "terraform apply -json tfplan | infraglass record" }] },
      { target: "#guide-toggle", title: "That's it", text: ["Press Guide to see this again, or ? for keyboard shortcuts."] },
    );
    return steps;
  }

  // findingWhy says, in a few words, why a finding's rule matters.
  function findingWhy(f) {
    const m = `${f.rule} ${f.message}`.toLowerCase();
    if (/administrator|admin|every action on every/.test(m)) return "anyone who gets this identity can do anything in the account, including granting themselves more";
    if (/poweruser/.test(m)) return "it allows every action except managing IAM, which still covers deleting data in every service";
    if (/principal \*|anyone|public/.test(m)) return "the policy lets in any AWS account, or anyone, with no condition to narrow it";
    if (/0\.0\.0\.0\/0|::\/0|internet/.test(m)) return "the port is reachable from the whole internet";
    if (/passrole/.test(m)) return "passing roles lets the holder hand a more powerful role to a service and act through it";
    if (/every resource|resource \*|"\*"/.test(m)) return "the action isn't limited to the resources that need it";
    if (/every .* action|:\*/.test(m)) return "it grants a whole service's actions instead of the few that are needed";
    return "the statement grants more than its resource needs";
  }

  function startTour() {
    hideTourHint(true);
    tour.steps = tourSteps();
    tour.i = 0;
    tour.viewBefore = state.view;
    tour.sidebarBefore = !$("sidebar").classList.contains("collapsed");
    $("tour").hidden = false;
    showTourStep();
  }

  function endTour() {
    $("tour").hidden = true;
    rememberTour();
    if (tour.viewBefore && state.view !== tour.viewBefore) setView(tour.viewBefore);
    if (tour.sidebarBefore === $("sidebar").classList.contains("collapsed")) toggleSidebar(tour.sidebarBefore, false);
    $("guide-toggle").focus();
  }

  function showTourStep() {
    const step = tour.steps[tour.i], last = tour.i === tour.steps.length - 1;
    if (step.prepare) step.prepare();
    if (step.view && state.view !== step.view) setView(step.view);
    // Show the sidebar for its steps; where it floats over the page, hide it for the others.
    const side = $("sidebar"), floats = getComputedStyle(side).position === "absolute";
    const want = step.sidebar ? true : floats ? false : tour.sidebarBefore;
    if (want === side.classList.contains("collapsed")) toggleSidebar(want, false);
    const t = tourElement(step);
    if (t && t.tagName === "DETAILS") t.open = true;
    if (t) t.scrollIntoView({ block: "nearest" });
    $("tour-step").textContent = `${tour.i + 1} of ${tour.steps.length}`;
    $("tour-title").textContent = step.title;
    $("tour-text").replaceChildren(...step.text.filter((t) => t !== "").map((t) => (typeof t === "string" ? document.createTextNode(t) : t.cmd ? el("pre", { class: "tour-cmd", text: t.cmd }) : el("code", { text: t.code }))));
    $("tour-back").hidden = tour.i === 0;
    $("tour-next").textContent = last ? "Done" : "Next";
    requestAnimationFrame(placeTour);
    $("tour-next").focus();
  }

  function tourElement(step) {
    if (!step.target) return null;
    if (step.role !== undefined && step.role >= 0) return document.querySelectorAll(step.target)[step.role] || null;
    return document.querySelector(step.target);
  }

  function tourTarget() {
    const step = tour.steps[tour.i];
    const t = step && (tourElement(step) || (step.fallback && document.querySelector(step.fallback)));
    const r = t && t.getBoundingClientRect();
    return r && r.width && r.height ? r : null;
  }

  // placeTour puts the highlight round the step's target and the card beside it: below, above,
  // right or left, wherever it fits, or over a target too big to sit beside.
  function placeTour() {
    if ($("tour").hidden) return;
    const spot = $("tour-spot"), card = $("tour-card"), r = tourTarget();
    const pad = 6, gap = 12, m = 12, W = innerWidth, H = innerHeight, cw = card.offsetWidth, ch = card.offsetHeight;
    let top, left;
    if (!r) {
      spot.className = "tour-spot none";
      Object.assign(spot.style, { top: `${H / 2}px`, left: `${W / 2}px`, width: "0px", height: "0px" });
      top = (H - ch) / 2;
      left = (W - cw) / 2;
    } else {
      spot.className = "tour-spot";
      const x = Math.max(m / 2, r.left - pad), y = Math.max(m / 2, r.top - pad);
      const w = Math.min(W - m / 2, r.right + pad) - x, h = Math.min(H - m / 2, r.bottom + pad) - y;
      Object.assign(spot.style, { top: `${y}px`, left: `${x}px`, width: `${w}px`, height: `${h}px` });
      const right = x + w + gap + cw <= W - m && [y, x + w + gap];
      const leftSide = x - gap - cw >= m && [y, x - gap - cw];
      const below = y + h + gap + ch <= H - m && [y + h + gap, x];
      const above = y - gap - ch >= m && [y - gap - ch, x];
      const order = w < W * 0.45 ? [right, leftSide, below, above] : [below, above, right, leftSide];
      // A target that fills the screen: the bottom-right corner covers the least of it.
      [top, left] = order.find(Boolean) || [H - ch - m, W - cw - m];
    }
    card.style.top = `${Math.min(Math.max(m, top), H - ch - m)}px`;
    card.style.left = `${Math.min(Math.max(m, left), W - cw - m)}px`;
  }

  function tourSeen() {
    try { return localStorage.getItem(TOUR_KEY) !== null; } catch { return false; }
  }

  function rememberTour() {
    try { localStorage.setItem(TOUR_KEY, "seen"); } catch { /* a private window keeps nothing */ }
  }

  function maybeOfferTour() {
    if (!tourSeen()) $("tour-hint").hidden = false;
  }

  function hideTourHint(remember) {
    $("tour-hint").hidden = true;
    if (remember) rememberTour();
  }

  function openHelp(open) {
    $("help").hidden = !open;
    if (open) $("help-close").focus();
  }

  function wire() {
    setupPanZoom();
    const search = $("search");
    let t = null;
    search.addEventListener("input", () => {
      clearTimeout(t);
      t = setTimeout(() => { state.search = search.value; render(); }, 120);
    });
    search.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter") {
        const hit = visibleResources().find(matchesSearch);
        if (hit) { select(hit.address); centreOn(hit.address); }
      }
      if (ev.key === "Escape") { search.value = ""; state.search = ""; render(); search.blur(); }
    });
    for (const b of document.querySelectorAll(".seg button")) b.addEventListener("click", () => setView(b.dataset.view));
    $("reload").addEventListener("click", () => loadSnapshot(true));
    $("export").addEventListener("click", exportSVG);
    $("sidebar-toggle").addEventListener("click", () => toggleSidebar());
    $("panel-close").addEventListener("click", () => select(null));
    $("panel-copy").addEventListener("click", async () => {
      try { await navigator.clipboard.writeText(state.selected || ""); toast("Address copied"); } catch { toast("Couldn't copy the address", "failed"); }
    });
    $("help-toggle").addEventListener("click", () => openHelp(true));
    $("guide-toggle").addEventListener("click", startTour);
    $("tour-next").addEventListener("click", () => {
      if (tour.i >= tour.steps.length - 1) endTour();
      else { tour.i++; showTourStep(); }
    });
    $("tour-back").addEventListener("click", () => { if (tour.i > 0) { tour.i--; showTourStep(); } });
    $("tour-skip").addEventListener("click", endTour);
    $("tour-hint-start").addEventListener("click", startTour);
    $("tour-hint-dismiss").addEventListener("click", () => hideTourHint(true));
    addEventListener("resize", () => requestAnimationFrame(placeTour));
    $("help-close").addEventListener("click", () => openHelp(false));
    $("help").addEventListener("click", (ev) => { if (ev.target === $("help")) openHelp(false); });
    for (const b of $("tabs").querySelectorAll("button")) b.addEventListener("click", () => { state.tab = b.dataset.tab; renderPanel(); });
    for (const th of document.querySelectorAll(".grid th")) th.addEventListener("click", () => {
      state.sort = { key: th.dataset.sort, asc: state.sort.key === th.dataset.sort ? !state.sort.asc : true };
      renderTable();
    });
    $("runs").addEventListener("change", (ev) => { state.runChoice = ev.target.value; refreshRuns(); });
    $("log-toggle").addEventListener("click", () => {
      const log = $("log");
      log.hidden = !log.hidden;
      $("log-toggle").setAttribute("aria-expanded", String(!log.hidden));
      renderLog(state.run);
    });
    document.addEventListener("keydown", (ev) => {
      if (ev.metaKey || ev.ctrlKey || ev.altKey) return;
      // During the tour: arrows move, Esc leaves, and the page's own shortcuts wait.
      if (!$("tour").hidden) {
        if (ev.key === "Escape") endTour();
        else if (ev.key === "ArrowRight") $("tour-next").click();
        else if (ev.key === "ArrowLeft" && !$("tour-back").hidden) $("tour-back").click();
        else return;
        ev.preventDefault();
        return;
      }
      if (ev.key === "Escape" && !$("help").hidden) { openHelp(false); return; }
      if (ev.target.matches("input, select, textarea")) return;
      const keys = {
        "/": () => search.focus(), "?": () => openHelp(true), Escape: () => select(null),
        f: () => fit(), g: () => setView("graph"), t: () => setView("table"), l: () => setView("runs"), e: () => setView("explore"),
        "[": () => toggleSidebar(), "+": () => zoomCentre(1.4), "=": () => zoomCentre(1.4), "-": () => zoomCentre(1 / 1.4),
        r: () => { if (state.info && state.info.reloadable) loadSnapshot(true); },
      };
      const fn = keys[ev.key];
      if (fn) { ev.preventDefault(); fn(); }
    });
    let saved = null;
    try { saved = localStorage.getItem("infraglass.sidebar"); } catch { /* private mode */ }
    if (saved === "closed" || (saved === null && window.innerWidth < 1100)) toggleSidebar(false, false);
  }

  async function main() {
    wire();
    try {
      state.info = await api("/api/info");
    } catch (err) {
      showError(err);
      return;
    }
    document.title = `${state.info.label} · Infraglass`;
    await loadSnapshot(false);
    if (state.info.live) {
      await refreshRuns();
      connectEvents();
    }
  }

  main();
})();
