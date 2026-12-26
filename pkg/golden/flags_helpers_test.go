package golden_test

import (
	"flag"
	"strconv"
)

func flagSet(name, value string) error { return flag.Set(name, value) }

func boolString(v bool) string { return strconv.FormatBool(v) }
