package main

import "fmt"

// Application-facing dialog values, independent of any UI framework.
type fileFilter struct{ DisplayName, Pattern string }
type fileDialogOptions struct {
	Title            string
	DefaultDirectory string
	DefaultFilename  string
	Filters          []fileFilter
}

func (a *App) saveFileDialog(o fileDialogOptions) (string, error) {
	if a.native == nil {
		return "", fmt.Errorf("界面尚未就绪")
	}
	return a.native.saveDialog(o)
}
func (a *App) openFileDialog(o fileDialogOptions) (string, error) {
	if a.native == nil {
		return "", fmt.Errorf("界面尚未就绪")
	}
	return a.native.openDialog(o, false)
}
func (a *App) openDirectoryDialog(o fileDialogOptions) (string, error) {
	if a.native == nil {
		return "", fmt.Errorf("界面尚未就绪")
	}
	return a.native.openDialog(o, true)
}
