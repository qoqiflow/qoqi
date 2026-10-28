package natives

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Positions in a string count characters, not bytes, as `text[i]` and
// strings.len do.

func init() {
	// transform wraps a function from a string to a string
	transform := func(name string, f func(string) string) Native {
		return Native{name, 1, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			return str(f(s))
		}}
	}
	// find wraps a search: the position in characters, or null
	find := func(name string, f func(s, part string) int) Native {
		return Native{name, 2, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			part, err := argString(args, 1)
			if err != nil {
				return nil, err
			}
			at := f(s, part)
			if at < 0 {
				return nil, nil
			}
			return int64(int64(utf8.RuneCountInString(s[:at]))), nil
		}}
	}

	// every wraps a question asked of each character: true when every
	// character answers yes, and there is at least one
	every := func(name string, yes func(rune) bool) Native {
		return Native{name, 1, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			if s == "" {
				return bool(false), nil
			}
			for _, r := range s {
				if !yes(r) {
					return bool(false), nil
				}
			}
			return bool(true), nil
		}}
	}
	// cased reports whether a text has letters, all of one case; what is
	// not a letter (a digit, a space) does not count
	cased := func(name string, ofCase func(rune) bool) Native {
		return Native{name, 1, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			letters := false
			for _, r := range s {
				if unicode.IsLetter(r) {
					if !ofCase(r) {
						return bool(false), nil
					}
					letters = true
				}
			}
			return bool(letters), nil
		}}
	}

	register("std.strings",
		// Letters of any alphabet, and digits of any script
		every("isLetters", unicode.IsLetter),
		every("isAlphanumeric", func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }),
		every("isSpaces", unicode.IsSpace),
		cased("isUpper", unicode.IsUpper),
		cased("isLower", unicode.IsLower),
		// How many bytes a text takes written in UTF-8, which is not how
		// many characters it has
		Native{"byteLength", 1, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			return int64(int64(len(s))), nil
		}},
		Native{"substring", 3, func(c *Context, args []Value) (Value, error) {
			if _, err := argString(args, 0); err != nil {
				return nil, err
			}
			from, err := argInt(args, 1)
			if err != nil {
				return nil, err
			}
			to, err := argInt(args, 2)
			if err != nil {
				return nil, err
			}
			text := args[0].(string)
			length := int64(utf8.RuneCountInString(text))
			if from < 0 || to > length || from > to {
				return nil, fmt.Errorf("range %d..%d is outside a text of %s", from, to, characters(length))
			}
			if from == 0 && to == length {
				return args[0], nil
			}
			return str(runeSlice(text, int(from), int(to)))
		}},
		find("indexOf", strings.Index),
		find("lastIndexOf", strings.LastIndex),
		transform("upper", strings.ToUpper),
		transform("lower", strings.ToLower),
		transform("trim", strings.TrimSpace),
		transform("trimStart", func(s string) string { return strings.TrimLeftFunc(s, unicode.IsSpace) }),
		transform("trimEnd", func(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) }),
		Native{"split", 2, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			sep, err := argString(args, 1)
			if err != nil {
				return nil, err
			}
			// An empty separator splits into characters, as strings.Split does
			return strs(strings.Split(s, sep))
		}},
		Native{"join", 2, func(c *Context, args []Value) (Value, error) {
			parts, err := argStrings(args, 0)
			if err != nil {
				return nil, err
			}
			sep, err := argString(args, 1)
			if err != nil {
				return nil, err
			}
			size := uint64(0)
			for i, part := range parts {
				size += uint64(len(part))
				if i > 0 {
					size += uint64(len(sep))
				}
			}
			if err := roomForText(size); err != nil {
				return nil, err
			}
			return str(strings.Join(parts, sep))
		}},
		Native{"replace", 3, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			old, err := argString(args, 1)
			if err != nil {
				return nil, err
			}
			with, err := argString(args, 2)
			if err != nil {
				return nil, err
			}
			if old == "" {
				return nil, fmt.Errorf("the text to replace is empty")
			}
			if len(with) > len(old) {
				grows := uint64(strings.Count(s, old)) * uint64(len(with)-len(old))
				if err := roomForText(uint64(len(s)) + grows); err != nil {
					return nil, err
				}
			}
			return str(strings.ReplaceAll(s, old, with))
		}},
		Native{"repeat", 2, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			n, err := argInt(args, 1)
			if err != nil {
				return nil, err
			}
			if n < 0 {
				return nil, fmt.Errorf("cannot repeat a text %d times", n)
			}
			// Checked before building it: the heap would only refuse the
			// result once Go had already allocated it
			if n > 0 && uint64(len(s)) > maxTextBytes/uint64(n) {
				return nil, fmt.Errorf("out of memory: a text of %d bytes, %d times, cannot be made", len(s), n)
			}
			if err := roomForText(uint64(len(s)) * uint64(n)); err != nil {
				return nil, err
			}
			return str(strings.Repeat(s, int(n)))
		}},
		Native{"parseInt", 1, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
			if err != nil || n < MinInt || n > MaxInt {
				return nil, nil
			}
			return int64(n), nil
		}},
		Native{"parseFloat", 1, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			s = strings.TrimSpace(s)
			if !isDecimal(s) {
				return nil, nil
			}
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, nil
			}
			return float64(f), nil
		}},
		Native{"code", 1, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			if s == "" {
				return nil, fmt.Errorf("an empty text has no first character")
			}
			r, _ := utf8.DecodeRuneInString(s)
			return int64(int64(r)), nil
		}},
		Native{"fromCode", 1, func(c *Context, args []Value) (Value, error) {
			n, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			if n < 0 || n > utf8.MaxRune || !utf8.ValidRune(rune(n)) {
				return nil, fmt.Errorf("%d is not the code of a character", n)
			}
			return str(string(rune(n)))
		}},
		Native{"hash", 1, func(c *Context, args []Value) (Value, error) {
			s, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			h := fnv.New64a()
			h.Write([]byte(s))
			// Kept non-negative and within an Int
			return int64(int64(h.Sum64() & uint64(MaxInt))), nil
		}},
	)
}

// characters says how many characters there are: "1 character", "3 characters".
func characters(n int64) string {
	if n == 1 {
		return "1 character"
	}
	return fmt.Sprintf("%d characters", n)
}

// isDecimal says whether a text is a number written the plain way, which
// is all parseFloat takes: a sign or none, digits with a point among them
// or not, at least one digit, then an exponent or none: "2.5", "-1e3",
// ".5", "5.", "+7". Not "nan", "inf", "1_000" or "0x1p4", which Go would
// read too.
func isDecimal(s string) bool {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		exponent := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			exponent++
		}
		if exponent == 0 {
			return false
		}
	}
	return i == len(s)
}

// runeSlice is the characters from..to of a text.
func runeSlice(s string, from, to int) string {
	start, n := len(s), 0
	for i := range s {
		if n == from {
			start = i
		}
		if n == to {
			return s[start:i]
		}
		n++
	}
	if from == n {
		start = len(s)
	}
	return s[start:]
}
