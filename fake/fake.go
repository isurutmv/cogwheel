// Package fake generates realistic-looking random data for seeders, factories and
// tests:
//
//	f := fake.New()
//	f.Name()          // "Maya Okafor"
//	f.Email()         // "maya.okafor42@example.com"
//	f.Sentence()      // "Quis nostrud exercitation ullamco laboris."
//	f.Unique(f.Email) // never repeats within this Faker
//
// It is safe for concurrent use. Seeded fakers produce the same sequence every
// run.
package fake

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	mrand "math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/clock"
)

// Faker generates fake data.
type Faker struct {
	mu   sync.Mutex
	r    *mrand.Rand
	seen map[string]bool
}

// New returns a randomly seeded Faker.
func New() *Faker {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return Seeded(binary.LittleEndian.Uint64(b[:8]) ^ binary.LittleEndian.Uint64(b[8:]))
}

// Seeded returns a Faker that produces the same values for the same seed.
func Seeded(seed uint64) *Faker {
	// Fake data needs speed and repeatability, not unpredictability.
	return &Faker{r: mrand.New(mrand.NewPCG(seed, seed^0x9e3779b97f4a7c15)), seen: map[string]bool{}} //nolint:gosec // see above
}

func (f *Faker) intn(n int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.r.IntN(n)
}

func (f *Faker) pick(list []string) string { return list[f.intn(len(list))] }

// Int returns a number in [min, max].
func (f *Faker) Int(min, max int) int {
	if max <= min {
		return min
	}
	return min + f.intn(max-min+1)
}

// Float returns a number in [min, max).
func (f *Faker) Float(min, max float64) float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return min + f.r.Float64()*(max-min)
}

// Bool returns true or false.
func (f *Faker) Bool() bool { return f.intn(2) == 1 }

// Chance returns true with the given probability in percent.
func (f *Faker) Chance(percent int) bool { return f.intn(100) < percent }

// Digits returns n random digits.
func (f *Faker) Digits(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte("0123456789"[f.intn(10)])
	}
	return b.String()
}

// Pick returns one of the values.
func Pick[T any](f *Faker, values ...T) T { return values[f.intn(len(values))] }

// Unique calls gen until it returns a value this Faker hasn't returned before:
// f.Unique(f.Email). It panics after 10,000 attempts.
func (f *Faker) Unique(gen func() string) string {
	for i := 0; i < 10000; i++ {
		v := gen()
		f.mu.Lock()
		if !f.seen[v] {
			f.seen[v] = true
			f.mu.Unlock()
			return v
		}
		f.mu.Unlock()
	}
	panic("fake: Unique ran out of values")
}

// ---- people ---------------------------------------------------------------------

// FirstName returns a first name.
func (f *Faker) FirstName() string { return f.pick(firstNames) }

// LastName returns a last name.
func (f *Faker) LastName() string { return f.pick(lastNames) }

// Name returns a full name.
func (f *Faker) Name() string { return f.FirstName() + " " + f.LastName() }

// Username returns a lower-case user name.
func (f *Faker) Username() string {
	return strings.ToLower(f.FirstName()) + Pick(f, "", ".", "_") + strings.ToLower(f.LastName()) + strconv.Itoa(f.Int(1, 99))
}

// Email returns an address at a reserved example domain, so mail never reaches
// a real person.
func (f *Faker) Email() string {
	return strings.ReplaceAll(f.Username(), "_", ".") + "@" + f.pick(exampleDomains)
}

// Phone returns a phone number in the reserved 555-01xx range.
func (f *Faker) Phone() string { return fmt.Sprintf("+1-%s-555-01%s", f.Digits(3), f.Digits(2)) }

// Password returns a random password of n characters (default 16).
func (f *Faker) Password(n ...int) string {
	length := 16
	if len(n) > 0 && n[0] > 0 {
		length = n[0]
	}
	const chars = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789!@#$%^&*"
	b := make([]byte, length)
	for i := range b {
		b[i] = chars[f.intn(len(chars))]
	}
	return string(b)
}

// Company returns a company name.
func (f *Faker) Company() string { return f.LastName() + " " + f.pick(companySuffixes) }

// JobTitle returns a job title.
func (f *Faker) JobTitle() string { return f.pick(jobLevels) + " " + f.pick(jobAreas) }

// ---- places ---------------------------------------------------------------------

// Street returns a street address.
func (f *Faker) Street() string {
	return strconv.Itoa(f.Int(1, 9999)) + " " + f.LastName() + " " + f.pick(streetSuffixes)
}

// City returns a city name.
func (f *Faker) City() string { return f.pick(cities) }

// Country returns a country name.
func (f *Faker) Country() string { return f.pick(countries) }

// PostCode returns a five-digit postal code.
func (f *Faker) PostCode() string { return f.Digits(5) }

// ---- text -----------------------------------------------------------------------

// Word returns a lorem ipsum word.
func (f *Faker) Word() string { return f.pick(lorem) }

// Words returns n words.
func (f *Faker) Words(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = f.Word()
	}
	return out
}

// Sentence returns a sentence of about words words (default 6-12).
func (f *Faker) Sentence(words ...int) string {
	n := f.Int(6, 12)
	if len(words) > 0 && words[0] > 0 {
		n = words[0]
	}
	s := strings.Join(f.Words(n), " ")
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// Sentences returns n sentences.
func (f *Faker) Sentences(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = f.Sentence()
	}
	return out
}

// Paragraph returns a paragraph of 3-6 sentences.
func (f *Faker) Paragraph() string { return strings.Join(f.Sentences(f.Int(3, 6)), " ") }

// Paragraphs returns n paragraphs.
func (f *Faker) Paragraphs(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = f.Paragraph()
	}
	return out
}

// Text returns n paragraphs separated by blank lines.
func (f *Faker) Text(n int) string { return strings.Join(f.Paragraphs(n), "\n\n") }

// Title returns a title-cased phrase of 3-6 words.
func (f *Faker) Title() string {
	ws := f.Words(f.Int(3, 6))
	for i, w := range ws {
		ws[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(ws, " ")
}

// Slug returns a URL slug of n words (default 3).
func (f *Faker) Slug(n ...int) string {
	count := 3
	if len(n) > 0 && n[0] > 0 {
		count = n[0]
	}
	return strings.Join(f.Words(count), "-")
}

// ---- internet ---------------------------------------------------------------------

// URL returns a URL at an example domain.
func (f *Faker) URL() string { return "https://" + f.pick(exampleDomains) + "/" + f.Slug(2) }

// IPv4 returns an address from the documentation ranges (RFC 5737).
func (f *Faker) IPv4() string {
	prefix := Pick(f, "192.0.2", "198.51.100", "203.0.113")
	return prefix + "." + strconv.Itoa(f.Int(1, 254))
}

// UUID returns a random version 4 UUID.
func (f *Faker) UUID() string {
	var b [16]byte
	f.mu.Lock()
	binary.LittleEndian.PutUint64(b[:8], f.r.Uint64())
	binary.LittleEndian.PutUint64(b[8:], f.r.Uint64())
	f.mu.Unlock()
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// HexColor returns a color like "#3fa2c1".
func (f *Faker) HexColor() string { return fmt.Sprintf("#%06x", f.intn(1<<24)) }

// ---- time ---------------------------------------------------------------------------

// Time returns a time between from and to, in UTC, truncated to the second.
func (f *Faker) Time(from, to time.Time) time.Time {
	if !to.After(from) {
		return from.UTC().Truncate(time.Second)
	}
	f.mu.Lock()
	d := time.Duration(f.r.Int64N(int64(to.Sub(from))))
	f.mu.Unlock()
	return from.Add(d).UTC().Truncate(time.Second)
}

// Past returns a time within the last d (default one year).
func (f *Faker) Past(d ...time.Duration) time.Time {
	span := 365 * 24 * time.Hour
	if len(d) > 0 {
		span = d[0]
	}
	now := clock.Now()
	return f.Time(now.Add(-span), now)
}

// Future returns a time within the next d (default one year).
func (f *Faker) Future(d ...time.Duration) time.Time {
	span := 365 * 24 * time.Hour
	if len(d) > 0 {
		span = d[0]
	}
	now := clock.Now()
	return f.Time(now, now.Add(span))
}
