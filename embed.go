package bookpress

import "embed"

//go:embed all:web
var WebFS embed.FS

//go:embed assets/panda_idle.ico
var PandaIdleICO []byte

//go:embed assets/panda_working.ico
var PandaWorkingICO []byte
