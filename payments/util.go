package payments

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/panniercms/pannier/schema"
)

// money writes a decimal value with two places: "145.00", or "" for none.
func money(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		s = x
	case *big.Rat:
		return x.FloatString(2)
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	default:
		s = fmt.Sprint(x)
	}
	r, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok {
		return ""
	}
	return r.FloatString(2)
}

// isAmount reports whether s is an amount as the payments keep them: digits,
// a point and two decimals, such as "145.00"; not "145", "145.0", "+145.00"
// or "-145.00", and no more digits than a record's decimal field holds
// (schema.DecimalDigits), so an amount the ledger accepts always fits the
// record it is for.
func isAmount(s string) bool {
	whole, cents, ok := strings.Cut(s, ".")
	return ok && whole != "" && len(whole) <= schema.DecimalDigits-2 && len(cents) == 2 && digits(whole) && digits(cents) && (len(whole) == 1 || whole[0] != '0')
}

// isCurrency reports whether s is a currency's ISO 4217 code, in capitals:
// "GBP", "EUR".
func isCurrency(s string) bool {
	if len(s) != 3 {
		return false
	}
	for _, c := range s {
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	return true
}

func digits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// toInt reads an integer field, which the store gives as a number of one
// type or another.
func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case *int64:
		if x != nil {
			return int(*x)
		}
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

// toTime reads a date and time field's value.
func toTime(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x
	case *time.Time:
		if x != nil {
			return *x
		}
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// isUUID reports whether s has a record ID's shape, which a payment's
// record, from the provider's data, may not.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case !strings.ContainsRune("0123456789abcdefABCDEF", c):
			return false
		}
	}
	return true
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
