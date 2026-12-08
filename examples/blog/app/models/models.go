// Package models holds the application's models: plain structs that embed
// orm.Model. `cogwheel generate` writes a typed table for each one into *_gen.go
// (cogwheel dev and cogwheel build run it for you), so you can query with
//
//	users, err := models.Users.Where(models.Users.Email.Eq(email)).Get(ctx)
package models

//go:generate go run github.com/isurutmv/cogwheel/cmd/cogwheel generate
