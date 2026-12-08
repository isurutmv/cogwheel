// Package middleware holds the application's HTTP middleware.
//
// Create one with `cogwheel make:middleware EnsureTokenIsValid`, then register it
// globally in bootstrap/app.go, on a route group with r.Middleware(...), or on a
// single route with .Middleware(...).
package middleware
