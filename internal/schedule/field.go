package schedule

import (
	"fmt"
	"strconv"
	"strings"
)

// alpha aceita só ASCII imprimível (80 caracteres = 80 bytes) e nunca trunca.
func alpha(name, v string, width int) (string, error) {
	for i := 0; i < len(v); i++ {
		if b := v[i]; b < 0x20 || b > 0x7E {
			return "", fmt.Errorf("schedule: field %s: byte 0x%02X at %d is not printable ASCII", name, b, i)
		}
	}
	if len(v) > width {
		return "", fmt.Errorf("schedule: field %s: %d chars exceed width %d", name, len(v), width)
	}
	return v + strings.Repeat(" ", width-len(v)), nil
}

func num(name string, v int, width int) (string, error) {
	if v < 0 {
		return "", fmt.Errorf("schedule: field %s: negative value %d", name, v)
	}
	return numStr(name, strconv.Itoa(v), width)
}

func numStr(name, v string, width int) (string, error) {
	if v == "" {
		return "", fmt.Errorf("schedule: field %s: empty numeric value", name)
	}
	for i := 0; i < len(v); i++ {
		if b := v[i]; b < '0' || b > '9' {
			return "", fmt.Errorf("schedule: field %s: %q is not numeric", name, v)
		}
	}
	if len(v) > width {
		return "", fmt.Errorf("schedule: field %s: %d digits exceed width %d", name, len(v), width)
	}
	return strings.Repeat("0", width-len(v)) + v, nil
}
