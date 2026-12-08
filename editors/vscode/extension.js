// The Cogwheel extension for VS Code. Plain JavaScript, no build step.
"use strict";
const vscode = require("vscode");
const cp = require("child_process");
const path = require("path");
const fs = require("fs");
const lib = require("./lib");

let routes = null; // promise of the parsed route list, cached until a Go file changes
let output;

// projectRoot finds the Cogwheel project of a file: the nearest directory with
// cmd/app/main.go, or the first workspace folder that has one.
function projectRoot(fromFile) {
  let dir = fromFile ? path.dirname(fromFile) : null;
  while (dir && dir !== path.dirname(dir)) {
    if (fs.existsSync(path.join(dir, "cmd", "app", "main.go"))) return dir;
    dir = path.dirname(dir);
  }
  for (const f of vscode.workspace.workspaceFolders || []) {
    if (fs.existsSync(path.join(f.uri.fsPath, "cmd", "app", "main.go"))) return f.uri.fsPath;
  }
  return null;
}

function activeRoot() {
  const ed = vscode.window.activeTextEditor;
  return projectRoot(ed ? ed.document.uri.fsPath : null);
}

function loadRoutes(root) {
  if (routes) return routes;
  const command = vscode.workspace.getConfiguration("cogwheel").get("routeListCommand");
  routes = new Promise((resolve, reject) => {
    cp.exec(command, { cwd: root, maxBuffer: 16 * 1024 * 1024 }, (err, stdout, stderr) => {
      if (err) {
        output.appendLine(stderr || String(err));
        reject(new Error("Listing the routes failed; see the Cogwheel output."));
        return;
      }
      try {
        resolve(lib.parseRoutes(stdout.slice(stdout.indexOf("["))));
      } catch (e) {
        reject(e);
      }
    });
  });
  routes.catch(() => { routes = null; });
  return routes;
}

// handlerLocation finds where a route's handler is defined.
async function handlerLocation(root, r) {
  if (r.file && fs.existsSync(r.file)) {
    return new vscode.Location(vscode.Uri.file(r.file), new vscode.Position(Math.max(r.line - 1, 0), 0));
  }
  const re = lib.handlerPattern(r.handler);
  if (!re) return null;
  const files = await vscode.workspace.findFiles(new vscode.RelativePattern(root, "**/*.go"), "**/{vendor,node_modules}/**", 2000);
  for (const uri of files) {
    const text = fs.readFileSync(uri.fsPath, "utf8");
    const line = lib.lineOf(text, re);
    if (line >= 0) return new vscode.Location(uri, new vscode.Position(line, 0));
  }
  return null;
}

async function open(loc) {
  const doc = await vscode.workspace.openTextDocument(loc.uri);
  const ed = await vscode.window.showTextDocument(doc);
  ed.selection = new vscode.Selection(loc.range.start, loc.range.start);
  ed.revealRange(loc.range, vscode.TextEditorRevealType.InCenter);
}

async function goToRoute() {
  const root = activeRoot();
  if (!root) {
    vscode.window.showWarningMessage("No Cogwheel project (cmd/app/main.go) in this workspace.");
    return;
  }
  const list = await vscode.window.withProgress(
    { location: vscode.ProgressLocation.Window, title: "Cogwheel: listing routes" },
    () => loadRoutes(root),
  ).catch((e) => { vscode.window.showErrorMessage(e.message); return null; });
  if (!list) return;
  const pick = await vscode.window.showQuickPick(
    list.map((r) => ({ label: `${r.methods.join("|")} ${r.pattern}`, description: r.name, detail: r.handler, route: r })),
    { placeHolder: "Search routes by path, name or handler", matchOnDescription: true, matchOnDetail: true },
  );
  if (!pick) return;
  const loc = await handlerLocation(root, pick.route);
  if (loc) await open(loc);
  else vscode.window.showInformationMessage(`Couldn't find ${pick.route.handler}; it may be a closure.`);
}

// Links from view, page and route names to their files.
const linkProvider = {
  provideDocumentLinks(doc) {
    const root = projectRoot(doc.uri.fsPath);
    if (!root) return [];
    const links = [];
    for (const ref of lib.findRefs(doc.getText(), doc.languageId === "go" ? "go" : "template")) {
      const range = new vscode.Range(doc.positionAt(ref.start), doc.positionAt(ref.end));
      if (ref.kind === "route") {
        const link = new vscode.DocumentLink(range);
        link.tooltip = `Go to the handler of route ${ref.name}`;
        link.data = { root, name: ref.name };
        links.push(link);
        continue;
      }
      const file = lib.candidates(ref.kind, ref.name).map((c) => path.join(root, c)).find((p) => fs.existsSync(p) && fs.statSync(p).isFile());
      if (file) {
        const link = new vscode.DocumentLink(range, vscode.Uri.file(file));
        link.tooltip = path.relative(root, file);
        links.push(link);
      }
    }
    return links;
  },
  async resolveDocumentLink(link) {
    const list = await loadRoutes(link.data.root);
    const r = list.find((x) => x.name === link.data.name);
    if (!r) throw new Error(`No route named ${link.data.name}`);
    const loc = await handlerLocation(link.data.root, r);
    if (!loc) throw new Error(`Couldn't find ${r.handler}`);
    link.target = loc.uri.with({ fragment: `L${loc.range.start.line + 1}` });
    return link;
  },
};

// Hovering a route name shows its method and path, once the routes are known.
const hoverProvider = {
  async provideHover(doc, pos) {
    const root = projectRoot(doc.uri.fsPath);
    if (!root) return null;
    const offset = doc.offsetAt(pos);
    const ref = lib.findRefs(doc.getText(), doc.languageId === "go" ? "go" : "template")
      .find((r) => r.kind === "route" && r.start <= offset && offset <= r.end);
    if (!ref) return null;
    const list = await loadRoutes(root).catch(() => null);
    const r = list && list.find((x) => x.name === ref.name);
    if (!r) return null;
    return new vscode.Hover(new vscode.MarkdownString().appendCodeblock(`${lib.routeSummary(r)}\n${r.handler}`, "text"));
  },
};

function activate(context) {
  output = vscode.window.createOutputChannel("Cogwheel");
  const selector = [{ language: "go" }, { language: "html" }, { language: "go-template" }];
  context.subscriptions.push(
    output,
    vscode.commands.registerCommand("cogwheel.goToRoute", goToRoute),
    vscode.commands.registerCommand("cogwheel.refreshRoutes", () => {
      routes = null;
      vscode.window.setStatusBarMessage("Cogwheel: routes will be listed again", 3000);
    }),
    vscode.commands.registerCommand("cogwheel.openDashboard", () => {
      const url = vscode.workspace.getConfiguration("cogwheel").get("appURL").replace(/\/$/, "");
      vscode.env.openExternal(vscode.Uri.parse(url + "/_cogwheel/dashboard"));
    }),
    vscode.languages.registerDocumentLinkProvider(selector, linkProvider),
    vscode.languages.registerHoverProvider(selector, hoverProvider),
    vscode.workspace.onDidSaveTextDocument((doc) => {
      if (doc.languageId === "go") routes = null; // routes or handlers may have moved
    }),
  );
}

function deactivate() {}

module.exports = { activate, deactivate };
