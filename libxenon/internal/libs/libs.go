// Package libs finds the shared libraries an app ships beside Go.
package libs

import (
	"path/filepath"
	"runtime"
)

// Path is where library name is in dir; on iOS, which takes no loose
// libraries, it is in framework.
func Path(dir, name, framework string) string {
	switch runtime.GOOS {
	case "ios":
		return filepath.Join(dir, framework+".framework", framework)
	case "darwin":
		return filepath.Join(dir, "lib"+name+".dylib")
	case "windows":
		return filepath.Join(dir, name+".dll")
	}
	return filepath.Join(dir, "lib"+name+".so")
}
