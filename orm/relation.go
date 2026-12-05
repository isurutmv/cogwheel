package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/isurutmv/torque/database"
)

// Eager is a relation that can be eager loaded onto models of type T. Every
// generated relation implements it.
type Eager[T any] interface {
	RelationName() string
	eagerLoad(ctx context.Context, parents []*T) error
}

// inChunk caps how many keys go into one IN list.
const inChunk = 1000

// rel holds eager-load constraints and nested relations for related model R.
type rel[R any] struct {
	constrain []func(*Query[R])
	nested    []Eager[R]
}

func (r rel[R]) withNested(nested []Eager[R]) rel[R] {
	r.nested = append(append([]Eager[R](nil), r.nested...), nested...)
	return r
}

func (r rel[R]) withConstraint(fn func(*Query[R])) rel[R] {
	r.constrain = append(append(([]func(*Query[R]))(nil), r.constrain...), fn)
	return r
}

func (r rel[R]) query(related *Table[R]) *Query[R] {
	q := related.Query()
	for _, fn := range r.constrain {
		fn(q)
	}
	return q.With(r.nested...)
}

// subquery builds an unbound query for EXISTS checks.
func (r rel[R]) subquery(related *Table[R], conds []database.Condition) *Query[R] {
	q := related.newQuery(nil, nil)
	for _, fn := range r.constrain {
		fn(q)
	}
	return q.Where(conds...)
}

func mustColumn[M any](t *Table[M], col, relation string) int {
	i, ok := t.index[col]
	if !ok {
		panic(fmt.Sprintf("orm: relation %s: %s has no column %q", relation, t.s.Table, col))
	}
	return i
}

// uniqueKeys collects the distinct non-nil values of column idx.
func uniqueKeys[M any](t *Table[M], models []*M, idx int) []any {
	seen := map[any]bool{}
	var keys []any
	for _, m := range models {
		k := normKey(t.s.Values(m)[idx])
		if k == nil || seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, k)
	}
	return keys
}

func chunkKeys(keys []any) [][]any {
	var out [][]any
	for len(keys) > inChunk {
		out = append(out, keys[:inChunk])
		keys = keys[inChunk:]
	}
	return append(out, keys)
}

func existsBuilder[R any](q *Query[R], correlate func(b *database.Builder)) *database.Builder {
	b, _ := q.build()
	b.Select(database.Raw("1"))
	correlate(b)
	return b
}

// ---- belongsTo ------------------------------------------------------------------

// BelongsTo is a relation where T holds the foreign key: a Post belongs to a User
// through posts.user_id.
type BelongsTo[T, R any] struct {
	name       string
	parent     *Table[T]
	related    *Table[R]
	foreignKey string
	ownerKey   string
	fk         int
	owner      int
	set        func(*T, *R)
	associate  func(*T, *R)
	rel[R]
}

// BelongsToDef configures NewBelongsTo.
type BelongsToDef[T, R any] struct {
	Name       string
	ForeignKey string       // column on T, e.g. "user_id"
	OwnerKey   string       // column on R (default: R's primary key)
	Set        func(*T, *R) // stores the loaded model in T's field
	Associate  func(*T, *R) // copies R's key into T's foreign key field
}

// NewBelongsTo creates a BelongsTo relation. Generated code calls it.
func NewBelongsTo[T, R any](parent *Table[T], related *Table[R], d BelongsToDef[T, R]) *BelongsTo[T, R] {
	if d.OwnerKey == "" {
		d.OwnerKey = related.s.PrimaryKey
	}
	r := &BelongsTo[T, R]{name: d.Name, parent: parent, related: related, foreignKey: d.ForeignKey,
		ownerKey: d.OwnerKey, set: d.Set, associate: d.Associate}
	r.fk = mustColumn(parent, d.ForeignKey, d.Name)
	r.owner = mustColumn(related, d.OwnerKey, d.Name)
	return r
}

// RelationName returns the relation's field name.
func (r *BelongsTo[T, R]) RelationName() string { return r.name }

// With eager loads relations of the related model too.
func (r *BelongsTo[T, R]) With(nested ...Eager[R]) *BelongsTo[T, R] {
	c := *r
	c.rel = r.rel.withNested(nested)
	return &c
}

// Where constrains which related models are loaded.
func (r *BelongsTo[T, R]) Where(conds ...database.Condition) *BelongsTo[T, R] {
	c := *r
	c.rel = r.rel.withConstraint(func(q *Query[R]) { q.Where(conds...) })
	return &c
}

// Scope constrains the related query with a function.
func (r *BelongsTo[T, R]) Scope(fn func(q *Query[R])) *BelongsTo[T, R] {
	c := *r
	c.rel = r.rel.withConstraint(fn)
	return &c
}

func (r *BelongsTo[T, R]) eagerLoad(ctx context.Context, parents []*T) error {
	keys := uniqueKeys(r.parent, parents, r.fk)
	if len(keys) == 0 {
		return nil
	}
	byKey := map[any]*R{}
	for _, chunk := range chunkKeys(keys) {
		rs, err := r.query(r.related).Where(database.In(r.related.qualified(r.ownerKey), chunk...)).Get(ctx)
		if err != nil {
			return fmt.Errorf("orm: load %s: %w", r.name, err)
		}
		for _, x := range rs {
			byKey[normKey(r.related.s.Values(x)[r.owner])] = x
		}
	}
	for _, p := range parents {
		if x, ok := byKey[normKey(r.parent.s.Values(p)[r.fk])]; ok {
			r.set(p, x)
		}
	}
	return nil
}

// Of returns a query for the model m belongs to.
func (r *BelongsTo[T, R]) Of(m *T) *Query[R] {
	return r.query(r.related).Where(database.Eq(r.related.qualified(r.ownerKey), r.parent.s.Values(m)[r.fk]))
}

// Get loads the model m belongs to (ErrNotFound when there is none).
func (r *BelongsTo[T, R]) Get(ctx context.Context, m *T) (*R, error) { return r.Of(m).First(ctx) }

// Associate points m at other: it sets the foreign key and the relation field.
// Save m afterwards.
func (r *BelongsTo[T, R]) Associate(m *T, other *R) {
	if r.associate != nil {
		r.associate(m, other)
	}
	r.set(m, other)
}

// Has matches parents whose related model exists (and matches conds):
//
//	models.Posts.Where(posts.Author.Has(users.Active.IsTrue()))
func (r *BelongsTo[T, R]) Has(conds ...database.Condition) database.Condition {
	return database.Exists(r.exists(conds))
}

// DoesntHave matches parents without a related model (matching conds).
func (r *BelongsTo[T, R]) DoesntHave(conds ...database.Condition) database.Condition {
	return database.NotExists(r.exists(conds))
}

func (r *BelongsTo[T, R]) exists(conds []database.Condition) *database.Builder {
	return existsBuilder(r.subquery(r.related, conds), func(b *database.Builder) {
		b.WhereColumn(r.related.qualified(r.ownerKey), "=", r.parent.qualified(r.foreignKey))
	})
}

// ---- hasOne / hasMany (and their polymorphic forms) -------------------------------

type hasCore[T, R any] struct {
	name       string
	parent     *Table[T]
	related    *Table[R]
	foreignKey string
	localKey   string
	typeColumn string
	typeValue  string
	fk         int
	local      int
	link       func(*R, *T)
	rel[R]
}

func newHasCore[T, R any](parent *Table[T], related *Table[R], name, foreignKey, localKey, typeColumn, typeValue string, link func(*R, *T)) hasCore[T, R] {
	if localKey == "" {
		localKey = parent.s.PrimaryKey
	}
	c := hasCore[T, R]{name: name, parent: parent, related: related, foreignKey: foreignKey, localKey: localKey,
		typeColumn: typeColumn, typeValue: typeValue, link: link}
	c.fk = mustColumn(related, foreignKey, name)
	c.local = mustColumn(parent, localKey, name)
	if typeColumn != "" {
		mustColumn(related, typeColumn, name)
	}
	return c
}

func (h *hasCore[T, R]) scoped(q *Query[R]) *Query[R] {
	if h.typeColumn != "" {
		q.Where(database.Eq(h.related.qualified(h.typeColumn), h.typeValue))
	}
	return q
}

func (h *hasCore[T, R]) fetch(ctx context.Context, parents []*T) (map[any][]*R, error) {
	keys := uniqueKeys(h.parent, parents, h.local)
	groups := map[any][]*R{}
	if len(keys) == 0 {
		return groups, nil
	}
	for _, chunk := range chunkKeys(keys) {
		q := h.scoped(h.query(h.related).Where(database.In(h.related.qualified(h.foreignKey), chunk...)))
		rs, err := q.Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("orm: load %s: %w", h.name, err)
		}
		for _, x := range rs {
			k := normKey(h.related.s.Values(x)[h.fk])
			groups[k] = append(groups[k], x)
		}
	}
	return groups, nil
}

func (h *hasCore[T, R]) parentKey(m *T) any { return normKey(h.parent.s.Values(m)[h.local]) }

func (h *hasCore[T, R]) of(m *T) *Query[R] {
	return h.scoped(h.query(h.related).Where(database.Eq(h.related.qualified(h.foreignKey), h.parent.s.Values(m)[h.local])))
}

func (h *hasCore[T, R]) exists(conds []database.Condition) *database.Builder {
	return existsBuilder(h.scoped(h.subquery(h.related, conds)), func(b *database.Builder) {
		b.WhereColumn(h.related.qualified(h.foreignKey), "=", h.parent.qualified(h.localKey))
	})
}

func (h *hasCore[T, R]) create(ctx context.Context, m *T, child R) (*R, error) {
	if h.link == nil {
		return nil, fmt.Errorf("orm: relation %s can't create children (no link function)", h.name)
	}
	h.link(&child, m)
	return h.related.Create(ctx, child)
}

// HasMany is a one-to-many relation where R holds the foreign key: a Post has
// many Comments through comments.post_id. Polymorphic morphMany relations use
// it too.
type HasMany[T, R any] struct {
	hasCore[T, R]
	set func(*T, []*R)
}

// HasManyDef configures NewHasMany.
type HasManyDef[T, R any] struct {
	Name       string
	ForeignKey string // column on R, e.g. "post_id"
	LocalKey   string // column on T (default: T's primary key)
	Set        func(*T, []*R)
	Link       func(*R, *T) // sets the child's foreign key; used by Create
}

// NewHasMany creates a HasMany relation. Generated code calls it.
func NewHasMany[T, R any](parent *Table[T], related *Table[R], d HasManyDef[T, R]) *HasMany[T, R] {
	return &HasMany[T, R]{hasCore: newHasCore(parent, related, d.Name, d.ForeignKey, d.LocalKey, "", "", d.Link), set: d.Set}
}

// MorphDef configures polymorphic hasMany/hasOne relations: R has {Morph}_id and
// {Morph}_type columns, and the type column holds Type (default: T's table name).
type MorphDef[T, R any] struct {
	Name     string
	Morph    string // e.g. "commentable"
	Type     string
	LocalKey string
	Link     func(*R, *T)
}

// NewMorphMany creates a polymorphic one-to-many relation.
func NewMorphMany[T, R any](parent *Table[T], related *Table[R], d MorphDef[T, R], set func(*T, []*R)) *HasMany[T, R] {
	typ := d.Type
	if typ == "" {
		typ = parent.s.Table
	}
	return &HasMany[T, R]{hasCore: newHasCore(parent, related, d.Name, d.Morph+"_id", d.LocalKey, d.Morph+"_type", typ, d.Link), set: set}
}

// RelationName returns the relation's field name.
func (r *HasMany[T, R]) RelationName() string { return r.name }

// With eager loads relations of the related models too.
func (r *HasMany[T, R]) With(nested ...Eager[R]) *HasMany[T, R] {
	c := *r
	c.rel = r.rel.withNested(nested)
	return &c
}

// Where constrains which related models are loaded.
func (r *HasMany[T, R]) Where(conds ...database.Condition) *HasMany[T, R] {
	c := *r
	c.rel = r.rel.withConstraint(func(q *Query[R]) { q.Where(conds...) })
	return &c
}

// Scope constrains the related query with a function (ordering, limits...).
func (r *HasMany[T, R]) Scope(fn func(q *Query[R])) *HasMany[T, R] {
	c := *r
	c.rel = r.rel.withConstraint(fn)
	return &c
}

func (r *HasMany[T, R]) eagerLoad(ctx context.Context, parents []*T) error {
	groups, err := r.fetch(ctx, parents)
	if err != nil {
		return err
	}
	for _, p := range parents {
		children := groups[r.parentKey(p)]
		if children == nil {
			children = []*R{}
		}
		r.set(p, children)
	}
	return nil
}

// Of returns a query for m's related models: posts.Comments.Of(post).Latest().Get(ctx).
func (r *HasMany[T, R]) Of(m *T) *Query[R] { return r.of(m) }

// Get loads m's related models.
func (r *HasMany[T, R]) Get(ctx context.Context, m *T) ([]*R, error) { return r.of(m).Get(ctx) }

// Create inserts child with its foreign key pointing at m.
func (r *HasMany[T, R]) Create(ctx context.Context, m *T, child R) (*R, error) {
	return r.create(ctx, m, child)
}

// Has matches parents with at least one related model (matching conds).
func (r *HasMany[T, R]) Has(conds ...database.Condition) database.Condition {
	return database.Exists(r.exists(conds))
}

// DoesntHave matches parents without related models (matching conds).
func (r *HasMany[T, R]) DoesntHave(conds ...database.Condition) database.Condition {
	return database.NotExists(r.exists(conds))
}

// HasOne is a one-to-one relation where R holds the foreign key: a User has one
// Profile through profiles.user_id.
type HasOne[T, R any] struct {
	hasCore[T, R]
	set func(*T, *R)
}

// HasOneDef configures NewHasOne.
type HasOneDef[T, R any] struct {
	Name       string
	ForeignKey string
	LocalKey   string
	Set        func(*T, *R)
	Link       func(*R, *T)
}

// NewHasOne creates a HasOne relation. Generated code calls it.
func NewHasOne[T, R any](parent *Table[T], related *Table[R], d HasOneDef[T, R]) *HasOne[T, R] {
	return &HasOne[T, R]{hasCore: newHasCore(parent, related, d.Name, d.ForeignKey, d.LocalKey, "", "", d.Link), set: d.Set}
}

// NewMorphOne creates a polymorphic one-to-one relation.
func NewMorphOne[T, R any](parent *Table[T], related *Table[R], d MorphDef[T, R], set func(*T, *R)) *HasOne[T, R] {
	typ := d.Type
	if typ == "" {
		typ = parent.s.Table
	}
	return &HasOne[T, R]{hasCore: newHasCore(parent, related, d.Name, d.Morph+"_id", d.LocalKey, d.Morph+"_type", typ, d.Link), set: set}
}

// RelationName returns the relation's field name.
func (r *HasOne[T, R]) RelationName() string { return r.name }

// With eager loads relations of the related model too.
func (r *HasOne[T, R]) With(nested ...Eager[R]) *HasOne[T, R] {
	c := *r
	c.rel = r.rel.withNested(nested)
	return &c
}

// Where constrains which related model is loaded.
func (r *HasOne[T, R]) Where(conds ...database.Condition) *HasOne[T, R] {
	c := *r
	c.rel = r.rel.withConstraint(func(q *Query[R]) { q.Where(conds...) })
	return &c
}

// Scope constrains the related query with a function.
func (r *HasOne[T, R]) Scope(fn func(q *Query[R])) *HasOne[T, R] {
	c := *r
	c.rel = r.rel.withConstraint(fn)
	return &c
}

func (r *HasOne[T, R]) eagerLoad(ctx context.Context, parents []*T) error {
	groups, err := r.fetch(ctx, parents)
	if err != nil {
		return err
	}
	for _, p := range parents {
		if children := groups[r.parentKey(p)]; len(children) > 0 {
			r.set(p, children[0])
		}
	}
	return nil
}

// Of returns a query for m's related model.
func (r *HasOne[T, R]) Of(m *T) *Query[R] { return r.of(m) }

// Get loads m's related model (ErrNotFound when there is none).
func (r *HasOne[T, R]) Get(ctx context.Context, m *T) (*R, error) { return r.of(m).First(ctx) }

// Create inserts child with its foreign key pointing at m.
func (r *HasOne[T, R]) Create(ctx context.Context, m *T, child R) (*R, error) {
	return r.create(ctx, m, child)
}

// Has matches parents whose related model exists (and matches conds).
func (r *HasOne[T, R]) Has(conds ...database.Condition) database.Condition {
	return database.Exists(r.exists(conds))
}

// DoesntHave matches parents without a related model (matching conds).
func (r *HasOne[T, R]) DoesntHave(conds ...database.Condition) database.Condition {
	return database.NotExists(r.exists(conds))
}

// ---- manyToMany ----------------------------------------------------------------

// ManyToMany is a relation through a pivot table: posts and tags through post_tag.
type ManyToMany[T, R any] struct {
	name            string
	parent          *Table[T]
	related         *Table[R]
	pivot           string
	foreignPivotKey string
	relatedPivotKey string
	parentKey       string
	relatedKey      string
	pk              int
	set             func(*T, []*R)
	rel[R]
}

// ManyToManyDef configures NewManyToMany.
type ManyToManyDef[T, R any] struct {
	Name            string
	Pivot           string // pivot table, e.g. "post_tag"
	ForeignPivotKey string // pivot column referencing T, e.g. "post_id"
	RelatedPivotKey string // pivot column referencing R, e.g. "tag_id"
	ParentKey       string // default: T's primary key
	RelatedKey      string // default: R's primary key
	Set             func(*T, []*R)
}

// NewManyToMany creates a ManyToMany relation. Generated code calls it.
func NewManyToMany[T, R any](parent *Table[T], related *Table[R], d ManyToManyDef[T, R]) *ManyToMany[T, R] {
	if d.ParentKey == "" {
		d.ParentKey = parent.s.PrimaryKey
	}
	if d.RelatedKey == "" {
		d.RelatedKey = related.s.PrimaryKey
	}
	r := &ManyToMany[T, R]{name: d.Name, parent: parent, related: related, pivot: d.Pivot,
		foreignPivotKey: d.ForeignPivotKey, relatedPivotKey: d.RelatedPivotKey,
		parentKey: d.ParentKey, relatedKey: d.RelatedKey, set: d.Set}
	r.pk = mustColumn(parent, d.ParentKey, d.Name)
	mustColumn(related, d.RelatedKey, d.Name)
	return r
}

// RelationName returns the relation's field name.
func (r *ManyToMany[T, R]) RelationName() string { return r.name }

// With eager loads relations of the related models too.
func (r *ManyToMany[T, R]) With(nested ...Eager[R]) *ManyToMany[T, R] {
	c := *r
	c.rel = r.rel.withNested(nested)
	return &c
}

// Where constrains which related models are loaded.
func (r *ManyToMany[T, R]) Where(conds ...database.Condition) *ManyToMany[T, R] {
	c := *r
	c.rel = r.rel.withConstraint(func(q *Query[R]) { q.Where(conds...) })
	return &c
}

// Scope constrains the related query with a function.
func (r *ManyToMany[T, R]) Scope(fn func(q *Query[R])) *ManyToMany[T, R] {
	c := *r
	c.rel = r.rel.withConstraint(fn)
	return &c
}

func (r *ManyToMany[T, R]) pivotCol(c string) string { return r.pivot + "." + c }

func (r *ManyToMany[T, R]) join(q *Query[R]) *Query[R] {
	return q.Tap(func(b *database.Builder) {
		b.Join(r.pivot, r.pivotCol(r.relatedPivotKey), "=", r.related.qualified(r.relatedKey))
	})
}

const pivotAlias = "torque_pivot_key"

func (r *ManyToMany[T, R]) eagerLoad(ctx context.Context, parents []*T) error {
	keys := uniqueKeys(r.parent, parents, r.pk)
	groups := map[any][]*R{}
	for _, chunk := range chunkKeys(keys) {
		if len(chunk) == 0 {
			continue
		}
		q := r.join(r.query(r.related)).Where(database.In(r.pivotCol(r.foreignPivotKey), chunk...))
		q.b.AddSelect(r.pivotCol(r.foreignPivotKey) + " as " + pivotAlias)
		b, err := q.build()
		if err != nil {
			return err
		}
		rows, err := b.Rows(ctx)
		if err != nil {
			return fmt.Errorf("orm: load %s: %w", r.name, err)
		}
		models, extras, err := r.related.scan(rows, pivotAlias)
		if err != nil {
			return err
		}
		if err := q.load(ctx, models); err != nil {
			return err
		}
		for i, m := range models {
			k := normKey(extras[i][0])
			groups[k] = append(groups[k], m)
		}
	}
	for _, p := range parents {
		children := groups[normKey(r.parent.s.Values(p)[r.pk])]
		if children == nil {
			children = []*R{}
		}
		r.set(p, children)
	}
	return nil
}

// Of returns a query for m's related models.
func (r *ManyToMany[T, R]) Of(m *T) *Query[R] {
	return r.join(r.query(r.related)).Where(database.Eq(r.pivotCol(r.foreignPivotKey), r.parent.s.Values(m)[r.pk]))
}

// Get loads m's related models.
func (r *ManyToMany[T, R]) Get(ctx context.Context, m *T) ([]*R, error) { return r.Of(m).Get(ctx) }

// Has matches parents linked to at least one related model (matching conds).
func (r *ManyToMany[T, R]) Has(conds ...database.Condition) database.Condition {
	return database.Exists(r.exists(conds))
}

// DoesntHave matches parents not linked to related models (matching conds).
func (r *ManyToMany[T, R]) DoesntHave(conds ...database.Condition) database.Condition {
	return database.NotExists(r.exists(conds))
}

func (r *ManyToMany[T, R]) exists(conds []database.Condition) *database.Builder {
	return existsBuilder(r.join(r.subquery(r.related, conds)), func(b *database.Builder) {
		b.WhereColumn(r.pivotCol(r.foreignPivotKey), "=", r.parent.qualified(r.parentKey))
	})
}

func (r *ManyToMany[T, R]) pivotTable(ctx context.Context) (*database.Builder, error) {
	db, err := r.parent.conn()
	if err != nil {
		return nil, err
	}
	return db.Table(r.pivot), nil
}

// Attach links m to related models by key: posts.Tags.Attach(ctx, post, tagID1, tagID2).
func (r *ManyToMany[T, R]) Attach(ctx context.Context, m *T, ids ...any) error {
	ids = flattenIDs(ids)
	if len(ids) == 0 {
		return nil
	}
	pt, err := r.pivotTable(ctx)
	if err != nil {
		return err
	}
	key := r.parent.s.Values(m)[r.pk]
	rows := make([]database.Map, len(ids))
	for i, id := range ids {
		rows[i] = database.Map{r.foreignPivotKey: key, r.relatedPivotKey: id}
	}
	return pt.Insert(ctx, rows...)
}

// Detach unlinks related models from m (all of them when no keys are given) and
// returns how many links were removed.
func (r *ManyToMany[T, R]) Detach(ctx context.Context, m *T, ids ...any) (int64, error) {
	pt, err := r.pivotTable(ctx)
	if err != nil {
		return 0, err
	}
	pt.Where(r.foreignPivotKey, r.parent.s.Values(m)[r.pk])
	if ids = flattenIDs(ids); len(ids) > 0 {
		pt.WhereIn(r.relatedPivotKey, ids)
	}
	return pt.Delete(ctx)
}

// Sync makes m linked to exactly the given keys, attaching and detaching as
// needed, in a transaction.
func (r *ManyToMany[T, R]) Sync(ctx context.Context, m *T, ids ...any) error {
	db, err := r.parent.conn()
	if err != nil {
		return err
	}
	ids = flattenIDs(ids)
	key := r.parent.s.Values(m)[r.pk]
	return db.Transaction(ctx, func(ctx context.Context) error {
		current, err := db.Table(r.pivot).Where(r.foreignPivotKey, key).Pluck(ctx, r.relatedPivotKey)
		if err != nil {
			return err
		}
		want := map[any]bool{}
		for _, id := range ids {
			want[normKey(id)] = true
		}
		have := map[any]bool{}
		var detach []any
		for _, c := range current {
			k := normKey(c)
			have[k] = true
			if !want[k] {
				detach = append(detach, c)
			}
		}
		if len(detach) > 0 {
			if _, err := db.Table(r.pivot).Where(r.foreignPivotKey, key).WhereIn(r.relatedPivotKey, detach).Delete(ctx); err != nil {
				return err
			}
		}
		var attach []any
		for _, id := range ids {
			if k := normKey(id); !have[k] {
				attach = append(attach, id)
				have[k] = true
			}
		}
		return r.Attach(ctx, m, attach...)
	})
}

func flattenIDs(ids []any) []any {
	var out []any
	for _, id := range ids {
		rv := reflect.ValueOf(id)
		if id != nil && rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() != reflect.Uint8 {
			for i := 0; i < rv.Len(); i++ {
				out = append(out, rv.Index(i).Interface())
			}
			continue
		}
		out = append(out, id)
	}
	return out
}

// ---- morphTo ----------------------------------------------------------------------

// MorphTarget is one model type a MorphTo relation can point at.
type MorphTarget[T any] interface {
	morphType() string
	loadMorph(ctx context.Context, ids []any, assign func(key any, v any)) error
}

type morphTarget[T, R any] struct {
	related *Table[R]
	typ     string
	set     func(*T, *R)
}

func (m morphTarget[T, R]) morphType() string { return m.typ }

func (m morphTarget[T, R]) loadMorph(ctx context.Context, ids []any, assign func(key any, v any)) error {
	for _, chunk := range chunkKeys(ids) {
		rs, err := m.related.Query().WhereKey(chunk...).Get(ctx)
		if err != nil {
			return err
		}
		for _, x := range rs {
			assign(normKey(m.related.Key(x)), x)
		}
	}
	return nil
}

// Target declares a model a MorphTo can point at. typ is the value stored in the
// type column (default: the related table name).
func Target[T, R any](related *Table[R], set func(*T, *R), typ ...string) MorphTarget[T] {
	t := related.s.Table
	if len(typ) > 0 && typ[0] != "" {
		t = typ[0]
	}
	return morphTarget[T, R]{related: related, typ: t, set: set}
}

// MorphTo is the inverse of a polymorphic relation: a Comment belongs to a Post
// or a Video through commentable_type and commentable_id.
type MorphTo[T any] struct {
	name    string
	parent  *Table[T]
	typeCol int
	idCol   int
	targets map[string]MorphTarget[T]
	setters map[string]func(*T, any)
}

// MorphToDef configures NewMorphTo.
type MorphToDef[T any] struct {
	Name    string
	Morph   string // e.g. "commentable": columns commentable_type and commentable_id
	Targets []MorphTarget[T]
}

// NewMorphTo creates a MorphTo relation. Generated code calls it.
func NewMorphTo[T any](parent *Table[T], d MorphToDef[T]) *MorphTo[T] {
	r := &MorphTo[T]{name: d.Name, parent: parent, targets: map[string]MorphTarget[T]{}, setters: map[string]func(*T, any){}}
	r.typeCol = mustColumn(parent, d.Morph+"_type", d.Name)
	r.idCol = mustColumn(parent, d.Morph+"_id", d.Name)
	for _, t := range d.Targets {
		r.targets[t.morphType()] = t
	}
	return r
}

// RelationName returns the relation's field name.
func (r *MorphTo[T]) RelationName() string { return r.name }

func (r *MorphTo[T]) eagerLoad(ctx context.Context, parents []*T) error {
	type group struct {
		ids     []any
		seen    map[any]bool
		parents map[any][]*T
	}
	groups := map[string]*group{}
	for _, p := range parents {
		vals := r.parent.s.Values(p)
		typ, _ := normKey(vals[r.typeCol]).(string)
		id := normKey(vals[r.idCol])
		if typ == "" || id == nil {
			continue
		}
		g := groups[typ]
		if g == nil {
			g = &group{seen: map[any]bool{}, parents: map[any][]*T{}}
			groups[typ] = g
		}
		if !g.seen[id] {
			g.seen[id] = true
			g.ids = append(g.ids, id)
		}
		g.parents[id] = append(g.parents[id], p)
	}
	for typ, g := range groups {
		target, ok := r.targets[typ]
		if !ok {
			return fmt.Errorf("orm: load %s: unknown morph type %q", r.name, typ)
		}
		err := target.loadMorph(ctx, g.ids, func(key any, v any) {
			for _, p := range g.parents[key] {
				target.(interface{ assign(*T, any) }).assign(p, v)
			}
		})
		if err != nil {
			return fmt.Errorf("orm: load %s: %w", r.name, err)
		}
	}
	return nil
}

func (m morphTarget[T, R]) assign(p *T, v any) { m.set(p, v.(*R)) }

var errBadCursor = errors.New("invalid pagination cursor")

// Deref copies pointed-to models into a slice of values, for relation fields
// declared as []Model instead of []*Model.
func Deref[R any](rs []*R) []R {
	out := make([]R, len(rs))
	for i, r := range rs {
		out[i] = *r
	}
	return out
}
