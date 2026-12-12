// Package resources contains application-owned assets independent of the working directory.
package resources

import _ "embed"

//go:embed icon.png
var Icon []byte
