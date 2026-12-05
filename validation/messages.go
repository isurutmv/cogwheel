package validation

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// defaultMessages are the English messages. Keys of size rules carry the kind of
// value: "min.string", "min.numeric", "min.array", "min.file".
var defaultMessages = map[string]string{
	"accepted":         "The :attribute field must be accepted.",
	"after":            "The :attribute field must be a date after :date.",
	"after_or_equal":   "The :attribute field must be a date after or equal to :date.",
	"alpha":            "The :attribute field must only contain letters.",
	"alpha_dash":       "The :attribute field must only contain letters, numbers, dashes, and underscores.",
	"alpha_num":        "The :attribute field must only contain letters and numbers.",
	"array":            "The :attribute field must be an array.",
	"ascii":            "The :attribute field must only contain single-byte alphanumeric characters and symbols.",
	"before":           "The :attribute field must be a date before :date.",
	"before_or_equal":  "The :attribute field must be a date before or equal to :date.",
	"between.array":    "The :attribute field must have between :min and :max items.",
	"between.file":     "The :attribute field must be between :min and :max kilobytes.",
	"between.numeric":  "The :attribute field must be between :min and :max.",
	"between.string":   "The :attribute field must be between :min and :max characters.",
	"boolean":          "The :attribute field must be true or false.",
	"confirmed":        "The :attribute field confirmation does not match.",
	"date":             "The :attribute field must be a valid date.",
	"date_format":      "The :attribute field must match the format :format.",
	"declined":         "The :attribute field must be declined.",
	"different":        "The :attribute field and :other must be different.",
	"digits":           "The :attribute field must be :digits digits.",
	"digits_between":   "The :attribute field must be between :min and :max digits.",
	"distinct":         "The :attribute field has a duplicate value.",
	"email":            "The :attribute field must be a valid email address.",
	"ends_with":        "The :attribute field must end with one of the following: :values.",
	"exists":           "The selected :attribute is invalid.",
	"file":             "The :attribute field must be a file.",
	"gt.array":         "The :attribute field must have more than :value items.",
	"gt.file":          "The :attribute field must be greater than :value kilobytes.",
	"gt.numeric":       "The :attribute field must be greater than :value.",
	"gt.string":        "The :attribute field must be greater than :value characters.",
	"gte.array":        "The :attribute field must have :value items or more.",
	"gte.file":         "The :attribute field must be greater than or equal to :value kilobytes.",
	"gte.numeric":      "The :attribute field must be greater than or equal to :value.",
	"gte.string":       "The :attribute field must be greater than or equal to :value characters.",
	"hex_color":        "The :attribute field must be a valid hexadecimal color.",
	"image":            "The :attribute field must be an image.",
	"in":               "The selected :attribute is invalid.",
	"integer":          "The :attribute field must be an integer.",
	"ip":               "The :attribute field must be a valid IP address.",
	"ipv4":             "The :attribute field must be a valid IPv4 address.",
	"ipv6":             "The :attribute field must be a valid IPv6 address.",
	"json":             "The :attribute field must be a valid JSON string.",
	"lowercase":        "The :attribute field must be lowercase.",
	"lt.array":         "The :attribute field must have less than :value items.",
	"lt.file":          "The :attribute field must be less than :value kilobytes.",
	"lt.numeric":       "The :attribute field must be less than :value.",
	"lt.string":        "The :attribute field must be less than :value characters.",
	"lte.array":        "The :attribute field must not have more than :value items.",
	"lte.file":         "The :attribute field must be less than or equal to :value kilobytes.",
	"lte.numeric":      "The :attribute field must be less than or equal to :value.",
	"lte.string":       "The :attribute field must be less than or equal to :value characters.",
	"max.array":        "The :attribute field must not have more than :max items.",
	"max.file":         "The :attribute field must not be greater than :max kilobytes.",
	"max.numeric":      "The :attribute field must not be greater than :max.",
	"max.string":       "The :attribute field must not be greater than :max characters.",
	"mimes":            "The :attribute field must be a file of type: :values.",
	"mimetypes":        "The :attribute field must be a file of type: :values.",
	"min.array":        "The :attribute field must have at least :min items.",
	"min.file":         "The :attribute field must be at least :min kilobytes.",
	"min.numeric":      "The :attribute field must be at least :min.",
	"min.string":       "The :attribute field must be at least :min characters.",
	"not_in":           "The selected :attribute is invalid.",
	"not_regex":        "The :attribute field format is invalid.",
	"numeric":          "The :attribute field must be a number.",
	"regex":            "The :attribute field format is invalid.",
	"required":         "The :attribute field is required.",
	"required_if":      "The :attribute field is required when :other is :value.",
	"required_unless":  "The :attribute field is required unless :other is in :values.",
	"required_with":    "The :attribute field is required when :values is present.",
	"required_without": "The :attribute field is required when :values is not present.",
	"same":             "The :attribute field must match :other.",
	"size.array":       "The :attribute field must contain :size items.",
	"size.file":        "The :attribute field must be :size kilobytes.",
	"size.numeric":     "The :attribute field must be :size.",
	"size.string":      "The :attribute field must be :size characters.",
	"starts_with":      "The :attribute field must start with one of the following: :values.",
	"string":           "The :attribute field must be a string.",
	"timezone":         "The :attribute field must be a valid timezone.",
	"ulid":             "The :attribute field must be a valid ULID.",
	"unique":           "The :attribute has already been taken.",
	"uppercase":        "The :attribute field must be uppercase.",
	"url":              "The :attribute field must be a valid URL.",
	"uuid":             "The :attribute field must be a valid UUID.",
}

var (
	msgMu      sync.RWMutex
	translator Translator
)

// Translator returns a translated message for the locale carried by ctx. Keys
// are "validation.<rule>" (for example "validation.min.string") and
// "validation.attributes.<field>". Return false to fall back to English. The
// i18n package provides one.
type Translator func(ctx context.Context, key string) (string, bool)

// UseTranslator sets the translator for messages and attribute names.
func UseTranslator(t Translator) {
	msgMu.Lock()
	translator = t
	msgMu.Unlock()
}

// SetMessage overrides the default message for a rule (or "rule.kind").
func SetMessage(rule, message string) {
	msgMu.Lock()
	defaultMessages[rule] = message
	msgMu.Unlock()
}

func translate(ctx context.Context, key string) (string, bool) {
	msgMu.RLock()
	t := translator
	msgMu.RUnlock()
	if t == nil || ctx == nil {
		return "", false
	}
	return t(ctx, key)
}

func defaultMessage(key string) (string, bool) {
	msgMu.RLock()
	defer msgMu.RUnlock()
	m, ok := defaultMessages[key]
	return m, ok
}

// replace fills :placeholders, longest names first so :max doesn't eat :maximum.
// Each placeholder also has a capitalized form (:Attribute).
func replace(msg string, params map[string]string) string {
	if !strings.Contains(msg, ":") {
		return msg
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	pairs := make([]string, 0, len(keys)*6)
	for _, k := range keys {
		v := params[k]
		pairs = append(pairs, ":"+strings.ToUpper(k), strings.ToUpper(v), ":"+capitalize(k), capitalize(v), ":"+k, v)
	}
	return strings.NewReplacer(pairs...).Replace(msg)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
