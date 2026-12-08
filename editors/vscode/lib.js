// Logic that doesn't need VS Code, so Node's test runner can cover it.
"use strict";

// parseRoutes reads `route:list --json` output into the routes worth showing.
function parseRoutes(text) {
  const list = JSON.parse(text);
  return list.map((r) => ({
    methods: (r.Methods || []).filter((m) => m !== "HEAD"),
    pattern: r.Pattern,
    name: r.Name || "",
    handler: r.Handler || "",
    file: r.File || "",
    line: r.Line || 0,
  }));
}

function escapeRegExp(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

// handlerPattern turns a handler name such as "controllers.(*PostController).Show"
// or "controllers.PostController.Index" into a regular expression matching its
// declaration, for method values whose location Go doesn't record. Plain
// functions ("routes.health") match `func health(`. Closures give null.
function handlerPattern(handler) {
  if (!handler || handler === "closure" || handler === "unknown") return null;
  let m = /^[\w-]+\.\(\*?(\w+)\)\.(\w+)$/.exec(handler) || /^[\w-]+\.(\w+)\.(\w+)$/.exec(handler);
  if (m) {
    return new RegExp(`^func\\s*\\(\\s*(?:\\w+\\s+)?\\*?${escapeRegExp(m[1])}\\s*\\)\\s*${escapeRegExp(m[2])}\\s*\\(`, "m");
  }
  m = /^[\w-]+\.(\w+)$/.exec(handler);
  if (m) return new RegExp(`^func\\s+${escapeRegExp(m[1])}\\s*\\(`, "m");
  return null;
}

// lineOf returns the 0-based line of a regular expression's first match, or -1.
function lineOf(text, re) {
  const m = re.exec(text);
  if (!m) return -1;
  return text.slice(0, m.index).split("\n").length - 1;
}

// References that link to files. Each regexp's first group is the name.
const goRefs = [
  { kind: "view", re: /\.View(?:Status)?\(\s*(?:\d+\s*,\s*)?"([^"]+)"/g },
  { kind: "view", re: /\.ViewBlock\(\s*[^,]+,\s*"([^"]+)"/g },
  { kind: "view", re: /htmx\.View(?:Status)?\(\s*\w+\s*,\s*(?:\d+\s*,\s*)?"([^"]+)"/g },
  { kind: "view", re: /\bView:\s*"([^"]+)"/g },
  { kind: "view", re: /\bRootView:\s*"([^"]+)"/g },
  { kind: "page", re: /inertia\.Render\(\s*\w+\s*,\s*"([^"]+)"/g },
  { kind: "route", re: /\.(?:RedirectRoute|URL|Route)\(\s*"([\w.-]+)"/g },
];
const templateRefs = [
  { kind: "view", re: /\{\{-?\s*(?:template|extends)\s+"([^"]+)"/g },
  { kind: "route", re: /\broute\s+"([\w.-]+)"/g },
];

// findRefs finds view, page and route references in a document. language is
// "go" or anything else (a template).
function findRefs(text, language) {
  const out = [];
  for (const { kind, re } of language === "go" ? goRefs : templateRefs) {
    re.lastIndex = 0;
    let m;
    while ((m = re.exec(text)) !== null) {
      const start = m.index + m[0].lastIndexOf(m[1]);
      out.push({ kind, name: m[1], start, end: start + m[1].length });
    }
  }
  return out.sort((a, b) => a.start - b.start);
}

// candidates lists the files a reference may point to, relative to the
// project root, most likely first.
function candidates(kind, name) {
  if (kind === "view") {
    const base = name.includes("/") ? name : name.replace(/\./g, "/");
    return [`resources/views/${base}.html`, `resources/views/${base}`];
  }
  if (kind === "page") {
    return ["jsx", "tsx", "vue", "js", "ts", "svelte"].map((ext) => `resources/js/Pages/${name}.${ext}`);
  }
  return [];
}

// routeSummary describes a route in one line.
function routeSummary(r) {
  return `${r.methods.join("|")} ${r.pattern}${r.name ? `  (${r.name})` : ""}`;
}

module.exports = { parseRoutes, handlerPattern, lineOf, findRefs, candidates, routeSummary };
