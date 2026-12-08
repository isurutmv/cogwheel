"use strict";
const test = require("node:test");
const assert = require("node:assert");
const lib = require("../lib");

test("parseRoutes reads route:list --json", () => {
  const routes = lib.parseRoutes(JSON.stringify([
    { Methods: ["GET", "HEAD"], Pattern: "/posts", Name: "posts.index", Handler: "controllers.PostController.Index", File: "", Line: 0 },
    { Methods: ["POST"], Pattern: "/posts", Name: "", Handler: "closure", File: "/app/routes/web.go", Line: 12 },
  ]));
  assert.deepStrictEqual(routes[0].methods, ["GET"]);
  assert.strictEqual(routes[0].name, "posts.index");
  assert.strictEqual(routes[1].file, "/app/routes/web.go");
  assert.strictEqual(lib.routeSummary(routes[0]), "GET /posts  (posts.index)");
});

test("handlerPattern finds method and function declarations", () => {
  const src = [
    "package controllers",
    "",
    "func (ctl PostController) Index(c *http.Context) error {",
    "func (*CommentController) Show(c *http.Context) error {",
    "func (p *PostController) Store(c *http.Context) error {",
    "func health(c *http.Context) error {",
  ].join("\n");
  assert.strictEqual(lib.lineOf(src, lib.handlerPattern("controllers.PostController.Index")), 2);
  assert.strictEqual(lib.lineOf(src, lib.handlerPattern("controllers.(*CommentController).Show")), 3);
  assert.strictEqual(lib.lineOf(src, lib.handlerPattern("controllers.(*PostController).Store")), 4);
  assert.strictEqual(lib.lineOf(src, lib.handlerPattern("routes.health")), 5);
  assert.strictEqual(lib.lineOf(src, lib.handlerPattern("controllers.PostController.Destroy")), -1);
  assert.strictEqual(lib.handlerPattern("closure"), null);
});

test("findRefs finds views, pages and routes in Go", () => {
  const src = [
    'return c.View("posts/index", data)',
    'return c.ViewStatus(404, "errors/missing", nil)',
    'return htmx.View(c, "posts/index", "list", data)',
    'return inertia.Render(c, "Auth/Login", nil)',
    'return c.RedirectRoute("posts.show", post.ID)',
    'msg := &mail.Message{View: "emails/welcome"}',
  ].join("\n");
  const refs = lib.findRefs(src, "go").map((r) => `${r.kind}:${r.name}`);
  assert.deepStrictEqual(refs, ["view:posts/index", "view:errors/missing", "view:posts/index", "page:Auth/Login", "route:posts.show", "view:emails/welcome"]);
  const first = lib.findRefs(src, "go")[0];
  assert.strictEqual(src.slice(first.start, first.end), "posts/index");
});

test("findRefs finds templates and routes in views", () => {
  const src = '{{extends "layouts/app"}}{{template "partials/nav" .}}<a href="{{route "posts.index"}}">';
  const refs = lib.findRefs(src, "html").map((r) => `${r.kind}:${r.name}`);
  assert.deepStrictEqual(refs, ["view:layouts/app", "view:partials/nav", "route:posts.index"]);
});

test("candidates maps names to files", () => {
  assert.deepStrictEqual(lib.candidates("view", "posts/index")[0], "resources/views/posts/index.html");
  assert.deepStrictEqual(lib.candidates("view", "posts.index")[0], "resources/views/posts/index.html");
  assert.ok(lib.candidates("page", "Auth/Login").includes("resources/js/Pages/Auth/Login.vue"));
  assert.deepStrictEqual(lib.candidates("route", "x"), []);
});
