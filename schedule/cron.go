package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron is a parsed five-field cron expression: minute, hour, day of month,
// month and day of week. Fields take *, lists (1,15), ranges (1-5), steps
// (*/10, 8-18/2) and names (JAN-DEC, SUN-SAT); day of week 7 is Sunday too.
// As in cron, when both day fields are restricted a day matching either runs.
type Cron struct {
	expr                         string
	minute, hour, dom, month, dw uint64
	domAny, dowAny               bool
}

var (
	monthNames = map[string]int{"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6, "JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12}
	dayNames   = map[string]int{"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6}
)

// ParseCron parses an expression such as "*/15 9-17 * * MON-FRI".
func ParseCron(expr string) (*Cron, error) {
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, fmt.Errorf("schedule: cron expression %q needs 5 fields", expr)
	}
	c := &Cron{expr: strings.Join(f, " ")}
	var err error
	if c.minute, err = field(f[0], 0, 59, nil); err != nil {
		return nil, err
	}
	if c.hour, err = field(f[1], 0, 23, nil); err != nil {
		return nil, err
	}
	if c.dom, err = field(f[2], 1, 31, nil); err != nil {
		return nil, err
	}
	if c.month, err = field(f[3], 1, 12, monthNames); err != nil {
		return nil, err
	}
	if c.dw, err = field(f[4], 0, 7, dayNames); err != nil {
		return nil, err
	}
	if c.dw&(1<<7) != 0 {
		c.dw |= 1 // 7 is Sunday
	}
	c.domAny, c.dowAny = f[2] == "*" || f[2] == "?", f[4] == "*" || f[4] == "?"
	return c, nil
}

// MustParseCron is ParseCron that panics.
func MustParseCron(expr string) *Cron {
	c, err := ParseCron(expr)
	if err != nil {
		panic(err)
	}
	return c
}

func field(s string, lo, hi int, names map[string]int) (uint64, error) {
	var bits uint64
	for _, part := range strings.Split(s, ",") {
		step := 1
		if i := strings.IndexByte(part, '/'); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("schedule: bad step in %q", s)
			}
			step, part = n, part[:i]
		}
		from, to := lo, hi
		switch {
		case part == "*" || part == "?":
		case strings.Contains(part, "-"):
			a, b, _ := strings.Cut(part, "-")
			var err error
			if from, err = value(a, names); err != nil {
				return 0, err
			}
			if to, err = value(b, names); err != nil {
				return 0, err
			}
		default:
			v, err := value(part, names)
			if err != nil {
				return 0, err
			}
			from, to = v, v
			if step > 1 {
				to = hi // "5/15" means from 5, every 15
			}
		}
		if from < lo || to > hi || from > to {
			return 0, fmt.Errorf("schedule: %q is out of range %d-%d", s, lo, hi)
		}
		for v := from; v <= to; v += step {
			bits |= 1 << v
		}
	}
	return bits, nil
}

func value(s string, names map[string]int) (int, error) {
	if v, ok := names[strings.ToUpper(s)]; ok {
		return v, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("schedule: %q is not a number or name", s)
	}
	return v, nil
}

// String returns the expression.
func (c *Cron) String() string { return c.expr }

// Matches reports whether the minute of t is due.
func (c *Cron) Matches(t time.Time) bool {
	return c.minute&(1<<t.Minute()) != 0 && c.hour&(1<<t.Hour()) != 0 &&
		c.month&(1<<int(t.Month())) != 0 && c.dayMatches(t)
}

// Next returns the first due minute after t (in t's location), or the zero
// time if none comes within five years.
func (c *Cron) Next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	end := t.AddDate(5, 0, 0)
	for t.Before(end) {
		switch {
		case c.month&(1<<int(t.Month())) == 0:
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
		case !c.dayMatches(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
		case c.hour&(1<<t.Hour()) == 0:
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
		case c.minute&(1<<t.Minute()) == 0:
			t = t.Add(time.Minute)
		default:
			return t
		}
	}
	return time.Time{}
}

func (c *Cron) dayMatches(t time.Time) bool {
	dom := c.dom&(1<<t.Day()) != 0
	dow := c.dw&(1<<int(t.Weekday())) != 0
	switch {
	case c.domAny && c.dowAny:
		return true
	case c.domAny:
		return dow
	case c.dowAny:
		return dom
	}
	return dom || dow
}
