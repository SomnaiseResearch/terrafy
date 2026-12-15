package cli

import (
	"fmt"
	"slices"
	"strings"
)

// severities are the finding severities, highest first.
var severities = []string{"critical", "high", "medium", "low", "info"}

// oneOf checks a flag value against the values the flag takes, so that a
// mistyped value fails instead of being ignored.
func oneOf(flag, value string, valid ...string) error {
	if slices.Contains(valid, value) {
		return nil
	}
	return fmt.Errorf("invalid --%s %q: use %s", flag, value, orList(valid))
}

// firstError returns the first error that is not nil.
func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// orList joins values for a message: "a, b or c".
func orList(values []string) string {
	if len(values) < 2 {
		return strings.Join(values, "")
	}
	return strings.Join(values[:len(values)-1], ", ") + " or " + values[len(values)-1]
}
