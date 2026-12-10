package platform

import "os/exec"

// OpenDirectory reveals a directory in the shell. It is a variable so tests can
// observe the request without launching Explorer.
var OpenDirectory = func(dir string) error {
	return exec.Command("explorer.exe", dir).Start()
}

// RevealInExplorer opens Explorer with the target directory selected in its
// parent folder so the user can inspect or delete it after quitting.
var RevealInExplorer = func(path string) error {
	return exec.Command("explorer.exe", "/select,"+path).Start()
}
