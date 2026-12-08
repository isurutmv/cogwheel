package ormgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePkg(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "models.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const prelude = "package models\n\nimport (\n\t\"time\"\n\n\t\"github.com/isurutmv/cogwheel/orm\"\n)\n\nvar _ time.Time\n\n"

func TestGenerateWritesAndCleans(t *testing.T) {
	dir := writePkg(t, prelude+`
type User struct {
	orm.Model
	Name  string
	Posts []*Post `+"`orm:\"hasMany\"`"+`
}

type Post struct {
	orm.Model
	UserID int64
	Author *User `+"`orm:\"belongsTo,foreignKey:user_id\"`"+`
	orm.SoftDeletes
}

type NotAModel struct{ X int }
`)
	stale := filepath.Join(dir, "gone_gen.go")
	os.WriteFile(stale, []byte(header+"\n\npackage models\n"), 0o644)
	mine := filepath.Join(dir, "mine_gen.go")
	os.WriteFile(mine, []byte("package models\n"), 0o644)

	res, err := Generate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Models, ",") != "Post,User" || len(res.Written) != 2 || len(res.Removed) != 1 {
		t.Errorf("result = %+v", res)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale generated file not removed")
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error("a hand-written *_gen.go file was removed")
	}
	src, _ := os.ReadFile(filepath.Join(dir, "user_gen.go"))
	for _, want := range []string{"type UserTable struct", "var Users = UserTable{", `ForeignKey: "user_id"`, "Link:       func(c *Post, m *User) { c.UserID = m.Model.ID }"} {
		if !strings.Contains(string(src), want) {
			t.Errorf("user_gen.go lacks %q:\n%s", want, src)
		}
	}
	again, err := Generate(dir)
	if err != nil || len(again.Written) != 0 || again.Unchanged != 2 {
		t.Errorf("second run = %+v, %v", again, err)
	}
}

func TestGenerateErrors(t *testing.T) {
	cases := map[string]string{
		"missing tag": `type User struct { orm.Model; Posts []*Post }
type Post struct { orm.Model }`,
		"add an orm tag": `type User struct { orm.Model; Best *Post }
type Post struct { orm.Model }`,
		"unknown relation": `type User struct { orm.Model; Posts []*Post ` + "`orm:\"hasLots\"`" + ` }
type Post struct { orm.Model }`,
		"no foreign key column": `type User struct { orm.Model }
type Post struct { orm.Model; Author *User ` + "`orm:\"belongsTo\"`" + ` }`,
		"has no column \"user_id\"": `type User struct { orm.Model; Posts []*Post ` + "`orm:\"hasMany\"`" + ` }
type Post struct { orm.Model }`,
		"orm.JSON": `type User struct { orm.Model; Tags []string }`,
		"needs a pointer": `type User struct { orm.Model; Profile Profile ` + "`orm:\"hasOne\"`" + ` }
type Profile struct { orm.Model; UserID int64 }`,
		"no model declares": `type Comment struct { orm.Model; ThingID int64; ThingType string; Thing any ` + "`orm:\"morphTo\"`" + ` }`,
		"has no \"id\" column": `//cogwheel:model
type Setting struct { Name string }`,
	}
	for want, body := range cases {
		dir := writePkg(t, prelude+body+"\n")
		_, err := Generate(dir)
		if err == nil {
			t.Errorf("%s: no error", want)
			continue
		}
		msg := err.Error()
		if want == "missing tag" {
			want = "add an orm tag"
		}
		if !strings.Contains(msg, want) {
			t.Errorf("error for %q:\n%s", want, msg)
		}
	}
}

func TestReservedNames(t *testing.T) {
	dir := writePkg(t, prelude+"type Stat struct { orm.Model; Count int; Table string }\n")
	files, err := Render(dir)
	if err != nil {
		t.Fatal(err)
	}
	src := string(files["stat_gen.go"])
	if !strings.Contains(src, "CountColumn orm.Column[int]") || !strings.Contains(src, "TableColumn orm.StringColumn") {
		t.Errorf("reserved names not renamed:\n%s", src)
	}
}
