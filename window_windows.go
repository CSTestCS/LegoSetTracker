package main

import (
	"runtime"
	"unsafe"

	"github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const windowTitle = "Lego Set Tracker"

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	findWindow          = user32.NewProc("FindWindowW")
	setForegroundWindow = user32.NewProc("SetForegroundWindow")
	showWindowProc      = user32.NewProc("ShowWindow")
	getSystemMetrics    = user32.NewProc("GetSystemMetrics")
	getDpiForSystem     = user32.NewProc("GetDpiForSystem")
)

// Windows delivers a window's messages only to the thread that created it.
func init() { runtime.LockOSThread() }

func utf16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

// firstInstance prevents two copies from overwriting each other's collection.
// If one is already open, its window is brought to the front instead.
func firstInstance() bool {
	_, err := windows.CreateMutex(nil, false, utf16(`Local\LegoSetTracker-instance`))
	if err != windows.ERROR_ALREADY_EXISTS {
		return true
	}
	if h, _, _ := findWindow.Call(0, uintptr(unsafe.Pointer(utf16(windowTitle)))); h != 0 {
		showWindowProc.Call(h, 9) // SW_RESTORE
		setForegroundWindow.Call(h)
	}
	return false
}

func openExternal(u string) error {
	return windows.ShellExecute(0, utf16("open"), utf16(u), nil, nil, windows.SW_SHOWNORMAL)
}

func showError(msg string) {
	windows.MessageBox(0, utf16(msg), utf16(windowTitle), windows.MB_OK|windows.MB_ICONERROR)
}

// scaled converts a size for a 100 % display to this display, within the screen.
func scaled(size int, metric uintptr) uint {
	dpi := uintptr(96)
	if getDpiForSystem.Find() == nil { // Windows 10 1607 and later
		dpi, _, _ = getDpiForSystem.Call()
	}
	screen, _, _ := getSystemMetrics.Call(metric)
	return uint(min(size*int(dpi)/96, int(screen)*92/100))
}

func showWindow(u, dataPath string) {
	const cxScreen, cyScreen = 0, 1
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		browserFallback(u)
		return
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  dataPath,
		WindowOptions: webview2.WindowOptions{
			Title: windowTitle, Width: scaled(1360, cxScreen), Height: scaled(880, cyScreen), IconId: 1, Center: true,
		},
	})
	if w == nil {
		browserFallback(u)
		return
	}
	defer w.Destroy()
	w.SetSize(int(scaled(820, cxScreen)), int(scaled(560, cyScreen)), webview2.HintMin)
	w.Navigate(u)
	w.Run()
}

// browserFallback covers PCs without WebView2, which ships with Windows 11 and
// current Windows 10: the default browser shows the same interface.
func browserFallback(u string) {
	openExternal(u)
	windows.MessageBox(0, utf16("Lego Set Tracker is open in your web browser, because the Microsoft Edge WebView2 Runtime is not installed on this PC.\n\nKeep this message open while you use it. Press OK to quit."),
		utf16(windowTitle), windows.MB_OK|windows.MB_ICONINFORMATION)
}
