package http

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	nethttp "net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Bind fills v (a pointer, usually to a struct) from the request:
//
//  1. the body, by Content-Type: JSON (`json` tags), urlencoded or multipart forms
//     (`form` tags; uploaded files bind to *multipart.FileHeader fields)
//  2. the query string (`query` tags)
//  3. request headers (`header` tags)
//  4. route parameters (`param` tags)
//
// Later sources win, so a route parameter can never be overridden by the body.
//
//	type UpdatePost struct {
//		ID    int    `param:"post"`
//		Title string `json:"title" form:"title"`
//		Draft bool   `query:"draft"`
//	}
//
// Malformed input yields a 400 error, an oversized body 413, and an unsupported
// Content-Type 415. Struct metadata is cached per type, so reflection cost is paid once.
func (c *Context) Bind(v any) error {
	elem, isStruct, err := bindTarget(v)
	if err != nil {
		return err
	}
	if err := c.bindBody(v, elem, isStruct); err != nil {
		return err
	}
	if !isStruct {
		return nil
	}
	info := structInfoFor(elem.Type())
	if len(info.query) > 0 {
		q := c.QueryValues()
		if err := bindValues(elem, info.query, func(name string) []string { return q[name] }); err != nil {
			return err
		}
	}
	if len(info.header) > 0 {
		if err := bindValues(elem, info.header, func(name string) []string { return c.req.Header.Values(name) }); err != nil {
			return err
		}
	}
	if len(info.param) > 0 {
		if err := bindValues(elem, info.param, func(name string) []string {
			if v := c.Param(name); v != "" {
				return []string{v}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// BindJSON decodes the body as JSON regardless of Content-Type.
func (c *Context) BindJSON(v any) error {
	if c.req.Body == nil || c.req.Body == nethttp.NoBody {
		return nil
	}
	return decodeJSON(c.req.Body, v)
}

// BindQuery fills `query`-tagged fields from the query string only.
func (c *Context) BindQuery(v any) error {
	elem, isStruct, err := bindTarget(v)
	if err != nil || !isStruct {
		return err
	}
	q := c.QueryValues()
	return bindValues(elem, structInfoFor(elem.Type()).query, func(name string) []string { return q[name] })
}

func bindTarget(v any) (reflect.Value, bool, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return reflect.Value{}, false, fmt.Errorf("cogwheel/http: Bind needs a non-nil pointer, got %T", v)
	}
	elem := rv.Elem()
	return elem, elem.Kind() == reflect.Struct, nil
}

func (c *Context) bindBody(v any, elem reflect.Value, isStruct bool) error {
	req := c.req
	if req.Body == nil || req.Body == nethttp.NoBody || req.ContentLength == 0 {
		return nil
	}
	ct, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	switch {
	case ct == "application/json" || strings.HasSuffix(ct, "+json"):
		return decodeJSON(req.Body, v)
	case ct == "application/x-www-form-urlencoded":
		if err := req.ParseForm(); err != nil {
			return bodyError(err)
		}
		if !isStruct {
			return nil
		}
		return bindForm(elem, req.PostForm, nil)
	case ct == "multipart/form-data":
		if err := req.ParseMultipartForm(defaultMaxMemory); err != nil {
			return bodyError(err)
		}
		if !isStruct {
			return nil
		}
		return bindForm(elem, req.MultipartForm.Value, req.MultipartForm.File)
	default:
		return ErrUnsupportedMediaType.WithInternal(fmt.Errorf("cannot bind Content-Type %q", ct))
	}
}

func decodeJSON(r io.Reader, v any) error {
	err := json.NewDecoder(r).Decode(v)
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	if mbe := (*nethttp.MaxBytesError)(nil); errors.As(err, &mbe) {
		return ErrRequestEntityTooLarge.WithInternal(err)
	}
	var (
		syntaxErr *json.SyntaxError
		typeErr   *json.UnmarshalTypeError
		invalid   *json.InvalidUnmarshalError
		mbe       *nethttp.MaxBytesError
	)
	switch {
	case errors.As(err, &mbe):
		return ErrRequestEntityTooLarge.WithInternal(err)
	case errors.As(err, &typeErr):
		field := typeErr.Field
		if field == "" {
			return NewError(StatusBadRequest, "The JSON body has the wrong shape.").WithInternal(err)
		}
		return NewError(StatusBadRequest, fmt.Sprintf("Invalid value for field %q.", field)).WithInternal(err)
	case errors.As(err, &invalid):
		return err // programming error: a non-pointer was passed
	case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF):
		return NewError(StatusBadRequest, "Malformed JSON body.").WithInternal(err)
	default:
		return NewError(StatusBadRequest, "Could not read the request body.").WithInternal(err)
	}
}

func bodyError(err error) error {
	var mbe *nethttp.MaxBytesError
	if errors.As(err, &mbe) {
		return ErrRequestEntityTooLarge.WithInternal(err)
	}
	return NewError(StatusBadRequest, "Could not read the request body.").WithInternal(err)
}

func bindForm(elem reflect.Value, values map[string][]string, files map[string][]*multipart.FileHeader) error {
	info := structInfoFor(elem.Type())
	if err := bindValues(elem, info.form, func(name string) []string { return values[name] }); err != nil {
		return err
	}
	for _, f := range info.files {
		fhs := files[f.name]
		if len(fhs) == 0 {
			continue
		}
		fv := elem.FieldByIndex(f.index)
		if fv.Kind() == reflect.Slice {
			fv.Set(reflect.ValueOf(fhs))
		} else {
			fv.Set(reflect.ValueOf(fhs[0]))
		}
	}
	return nil
}

// ---- Struct metadata --------------------------------------------------------

type fieldInfo struct {
	index []int
	name  string
}

type structInfo struct {
	form, query, param, header, files []fieldInfo
}

var (
	structCache    sync.Map // reflect.Type -> *structInfo
	fileHeaderType = reflect.TypeFor[*multipart.FileHeader]()
	fileSliceType  = reflect.TypeFor[[]*multipart.FileHeader]()
	durationType   = reflect.TypeFor[time.Duration]()
	textUnmarshal  = reflect.TypeFor[encoding.TextUnmarshaler]()
)

func structInfoFor(t reflect.Type) *structInfo {
	if v, ok := structCache.Load(t); ok {
		return v.(*structInfo)
	}
	info := &structInfo{}
	collectFields(t, nil, info)
	v, _ := structCache.LoadOrStore(t, info)
	return v.(*structInfo)
}

func collectFields(t reflect.Type, parent []int, info *structInfo) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		idx := make([]int, len(parent)+1)
		copy(idx, parent)
		idx[len(parent)] = i
		if f.Anonymous && f.Type.Kind() == reflect.Struct && f.Tag == "" {
			collectFields(f.Type, idx, info)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name, ok := tagName(f.Tag.Get("form")); ok {
			if f.Type == fileHeaderType || f.Type == fileSliceType {
				info.files = append(info.files, fieldInfo{idx, name})
			} else {
				info.form = append(info.form, fieldInfo{idx, name})
			}
		}
		if name, ok := tagName(f.Tag.Get("query")); ok {
			info.query = append(info.query, fieldInfo{idx, name})
		}
		if name, ok := tagName(f.Tag.Get("param")); ok {
			info.param = append(info.param, fieldInfo{idx, name})
		}
		if name, ok := tagName(f.Tag.Get("header")); ok {
			info.header = append(info.header, fieldInfo{idx, name})
		}
	}
}

func tagName(tag string) (string, bool) {
	name, _, _ := strings.Cut(tag, ",")
	if name == "" || name == "-" {
		return "", false
	}
	return name, true
}

// ---- Value conversion -------------------------------------------------------

type unsupportedTypeError struct{ t reflect.Type }

func (e unsupportedTypeError) Error() string {
	return "cogwheel/http: cannot bind into field of type " + e.t.String()
}

func bindValues(elem reflect.Value, fields []fieldInfo, get func(string) []string) error {
	for _, f := range fields {
		vals := get(f.name)
		if len(vals) == 0 {
			continue
		}
		if err := setField(elem.FieldByIndex(f.index), vals); err != nil {
			var ut unsupportedTypeError
			if errors.As(err, &ut) {
				return err // programming error, reported as 500
			}
			return NewError(StatusBadRequest, fmt.Sprintf("Invalid value for %q.", f.name)).WithInternal(err)
		}
	}
	return nil
}

func setField(v reflect.Value, vals []string) error {
	if v.Kind() == reflect.Slice && v.Type().Elem().Kind() != reflect.Uint8 && !reflect.PointerTo(v.Type()).Implements(textUnmarshal) {
		s := reflect.MakeSlice(v.Type(), len(vals), len(vals))
		for i, raw := range vals {
			if err := setScalar(s.Index(i), raw); err != nil {
				return err
			}
		}
		v.Set(s)
		return nil
	}
	return setScalar(v, vals[0])
}

func setScalar(v reflect.Value, raw string) error {
	if v.Kind() == reflect.Pointer {
		if raw == "" {
			return nil
		}
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
	if v.CanAddr() && v.Addr().Type().Implements(textUnmarshal) {
		if raw == "" {
			return nil
		}
		return v.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(raw))
	}
	if v.Kind() != reflect.String && raw == "" {
		return nil // empty form inputs leave non-string fields at their zero value
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(raw)
	case reflect.Bool:
		b, err := parseBool(raw)
		if err != nil {
			return err
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.Type() == durationType {
			d, err := time.ParseDuration(raw)
			if err != nil {
				return err
			}
			v.SetInt(int64(d))
			return nil
		}
		n, err := strconv.ParseInt(raw, 10, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(raw, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetFloat(f)
	default:
		return unsupportedTypeError{v.Type()}
	}
	return nil
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "1", "true", "on", "yes":
		return true, nil
	case "0", "false", "off", "no":
		return false, nil
	}
	return false, fmt.Errorf("invalid boolean %q", s)
}
