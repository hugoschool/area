// Package buildinfo holds metadata injected when the backend binary is built.
package buildinfo

// Commit is the commit the binary was built from. It is set at build time with
// -ldflags "-X github.com/hugoschool/area/backend/buildinfo.Commit=<sha>".
var Commit = "unknown"
