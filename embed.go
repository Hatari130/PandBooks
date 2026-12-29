package bookpress

import "embed"

// Package only the active UI. Keep the previous artwork out of the binary.
//
//go:embed web/*.html web/*.css web/*.js web/*.webp web/paper-grain.svg web/icons/*.svg web/vendor
var WebFS embed.FS

//go:embed assets/mujian.ico
var IdleICO []byte

//go:embed assets/mujian_working.ico
var WorkingICO []byte
