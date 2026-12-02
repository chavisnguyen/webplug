// Package browser abstracts the browser. The rest of webplug only knows these two interfaces,
// so Camoufox can be swapped for another browser, or replaced by a fake in tests.
package browser

// Page is a page open in a browser session.
type Page interface {
	Goto(url string) error
	Evaluate(expr string, arg ...any) (any, error)
	URL() string
	Screenshot() ([]byte, error)
	StorageState() ([]byte, error)      // the session's cookies and local storage, as JSON
	SetStorageState(state []byte) error // load such a state into the session
	Closed() bool                       // the user closed the window
	Close() error                       // close the whole session (cookies stay behind in profileDir)
}

// Launcher opens a persistent session (cookies, localStorage) in profileDir.
type Launcher interface {
	Launch(profileDir string, headless bool) (Page, error)
}
