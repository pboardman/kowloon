package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type themeColor uint32

// The original sidebar red is xterm palette entry 203.
const defaultThemeColor themeColor = 0xff5f5f

func parseThemeColor(input string) (themeColor, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return defaultThemeColor, nil
	}
	hex := strings.TrimPrefix(input, "#")
	rgb, err := strconv.ParseUint(hex, 16, 24)
	if len(hex) != 6 || err != nil {
		return 0, errors.New("Use 6 hex digits (#33AAFF)")
	}
	return themeColor(rgb), nil
}

func (c themeColor) hex() string {
	return fmt.Sprintf("#%06X", c)
}

func (c themeColor) foreground() string {
	if c == defaultThemeColor {
		return themeRed
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", c>>16, c>>8&255, c&255)
}

func (p runtimePaths) themeColorPath() string { return filepath.Join(p.config, "theme-color") }

func (p runtimePaths) loadThemeColor() (themeColor, error) {
	data, err := os.ReadFile(p.themeColorPath())
	if errors.Is(err, os.ErrNotExist) {
		return defaultThemeColor, nil
	}
	if err != nil {
		return defaultThemeColor, err
	}
	color, err := parseThemeColor(string(data))
	if err != nil {
		return defaultThemeColor, fmt.Errorf("invalid theme color in %s: %w", p.themeColorPath(), err)
	}
	return color, nil
}
