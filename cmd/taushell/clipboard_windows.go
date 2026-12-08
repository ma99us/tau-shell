package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procIsClipboardFormatAvailable  = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFormatW    = user32.NewProc("RegisterClipboardFormatW")
	clipboardImageStandardFormats   = []uintptr{2, 8, 17} // CF_BITMAP, CF_DIB, CF_DIBV5
	clipboardImageRegisteredFormats = []string{"PNG"}
)

// ClipboardHasImage reports whether the clipboard holds an image. It checks
// format availability only and never reads the clipboard contents.
func (application *App) ClipboardHasImage() bool {
	formats := append([]uintptr{}, clipboardImageStandardFormats...)
	for _, name := range clipboardImageRegisteredFormats {
		pointer, err := windows.UTF16PtrFromString(name)
		if err != nil {
			continue
		}
		if format, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(pointer))); format != 0 {
			formats = append(formats, format)
		}
	}
	for _, format := range formats {
		if available, _, _ := procIsClipboardFormatAvailable.Call(format); available != 0 {
			return true
		}
	}
	return false
}
