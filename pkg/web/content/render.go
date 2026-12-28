// Package content loads a page and turns it into pixels: fetch, DOM, CSS,
// WebAssembly canvases, layout, and paint. It is the milestone's content/
// layer (Chromium's content embedding without a browser UI).
package content

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"godeep/board/clock"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/html"
	"github.com/darianmavgo/gomium/web/idb"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
	"github.com/darianmavgo/gomium/web/raster"
	"github.com/darianmavgo/gomium/web/trace"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/value"
	"github.com/darianmavgo/gomium/web/webrtc"
)

// DefaultViewport is the layout width when none is configured.
const DefaultViewport = 800

// Options controls one render or page load.
type Options struct {
	ViewportWidth  float64
	ViewportHeight float64
	Fetcher        *fetch.Fetcher
	Permissions    Permissions                                                       // how to ask the person; nothing: what would be asked is refused
	asks           *asks                                                             // for a frame
	Passwords      Passwords                                                         // the saved ones, to fill in forms with; nil: none are, and none are saved
	Authenticators Authenticators                                                    // optional platform WebAuthn/passkey authenticator for the page and its frames
	Store          *settings.Store                                                   // optional persistent profile store for origin localStorage
	insecure       bool                                                              // in a page that is no secure context, or itself none
	passkeys       *passkeys                                                         // of the page around it
	srcdoc         bool                                                              // it is the markup of an iframe
	blank          bool                                                              // it is the empty page of an iframe without an address
	mime           string                                                            // of a file that isn't a page, for scripts
	SessionStorage map[string]map[string]string                                      // optional tab-scoped sessionStorage (origin -> key -> value)
	Broadcast      *BroadcastBus                                                     // optional session-wide same-origin BroadcastChannel bus
	ScriptCache    *v8.ScriptCache                                                   // optional profile-scoped compiled JS bytecode cache
	Window         *Window                                                           // optional: which of the browser's windows the page is for
	History        *History                                                          // the tab's history around the page; nil if it has one of its own
	Header         http.Header                                                       // of the answer that brought the document
	Answer         *fetch.Response                                                   // that answer, for Navigation Timing
	Good           bool                                                              // the document is the answer 200 to a GET
	Charset        string                                                            // what the document was decoded from, "" for UTF-8
	view           *ownView                                                          // for a document that shows a file (ShowAnswer)
	Media          MediaProvider                                                     // optional real camera/mic provider
	BindWebRTC     func(ctx context.Context, mgr *webrtc.Manager, pcID string) error // optional live hardware WebRTC MediaBridge binder
	Sound          SoundFunc                                                         // optional speakers for <video> and <audio>; nil plays them silently
	SoundDelay     time.Duration                                                     // from when Sound takes a sample until it is heard: pictures wait as long
	SoundClock     func() time.Duration                                              // the same by the speakers' own clock, for the sample that Sound asks for: pictures follow it. nil: SoundDelay
	VideoDecoder   VideoDecoderFunc                                                  // optional hardware decoder for H.264
	NoVP9          bool                                                              // VideoDecoder is not to have VP9: software decodes it, and sites are told to stream H.264
	MediaKeys      *MediaKeys                                                        // optional: gives the page the media keys
	ChooseFiles    ChooseFilesFunc                                                   // has the person choose files for a form; nil: nothing opens
	Fullscreen     bool                                                              // the window can show an element on the full screen
	Float          func(*Float) bool                                                 // optional: opens a small window for a video, over all others
	noFloat        bool                                                              // the page around it doesn't let it have one
	noKeys         bool                                                              // nor MediaKeys
	// For a frame: its document asks for the full screen, or gives it back.
	// It reports whether the page around it knows its size.
	onFull              func(on bool) bool
	MediaLog            func(string)                                      // told the steps of playback, without names or addresses
	NoJS                bool                                              // disable JavaScript execution
	ReferrerPolicy      string                                            // the document response's Referrer-Policy header
	Cache               string                                            // how the document is asked for, as fetch.Request.Cache: "no-cache" to load it again, "force-cache" to go back to it
	Referrer            string                                            // the Referer that the document was asked for with, for document.referrer
	Settle              time.Duration                                     // virtual clock settle duration after load
	SkipExternalScripts bool                                              // run inline scripts without fetching external src
	WallClock           bool                                              // use real wall clock for performance.now() instead of virtual clock
	DarkMode            bool                                              // evaluate prefers-color-scheme: dark for CSS @media and window.matchMedia
	ParentPostMessage   func(dataJSON, targetOrigin string, led *v8.Sent) // optional cross-frame postMessage callback for iframe sub-realms
	base                *url.URL                                          // for a document without an address of its own
	origin              string                                            // likewise; "" for that of the address
	files               bool                                              // likewise: it is written in a page that is a file
	ports               *portHub
	onSpend             func()
	turn                func(*Page, func()) bool // see Page.turn
	forFrame            *frame                   // that shows it, in the page around
	frameOf             *Page
	seat                seat
	noPopups            bool
	boundPopups         bool // its sandbox counts for windows that it opens too
	noDownloads         bool
	dialogs             dialogs // of the page around it
	frameAllow          string  // the allow attribute of the frame that it is in
	lead                leading
	isolation           isolation  // of the page around it, as isolationIn gives it
	policies            fetch.CSPs // of the document that this one is a part of
	came                *arrived   // see Page.came
	Visit               string     // "reload", or "back_forward" for a page of the tab's history
	Dialog              DialogFunc // shows alert, confirm and prompt; nil: they are answered with no
	NoWorkerPages       bool       // FetchPage doesn't ask service workers
	control             *swVersion // the service worker of the page it inherits from
	Hidden              bool       // the page opens in a tab behind another
	Unfocused           bool       // the keyboard is with the developer tools, see SetFocused
	quiet, away         bool       // see quietAway and frameAway
	unshownFrame        bool       // see setUnshown
	name                *frameName // nil: not in a frame
	framesMade          int
	newFrames           bool    // the parser has brought iframes since framesBegin
	outer               *Page   // see Page.outermost
	mimeType            string  // of the answer that brought it
	signed              *SignIn // for a frame: what was sent from the page that was there
	onSigned            func(SignIn)
	from                use         // see carry
	above               func() bool // for a frame: see Page.heard
	ruled, given        bool
	onUsed              func(origin string)
	leaveHeard          *atomic.Bool                     // see Page.leaveHeard
	Opaque              bool                             // a sandbox whose origin is no other's
	IframeDepth         int                              // how many pages it is in
	frameIn             *Page                            // the nearest of them
	around              []string                         // their addresses
	ancestors           []string                         // their origins, the nearest first
	maker               *url.URL                         // see clientURL
	ByBrowser           bool                             // no page has led to this one or opened its window
	place               *tabWindow                       // that the page is in, nil for one of its own
	onConsole           func(level, text, source string) // is told of each line of the console
	onNote              func(ConsoleEntry)               // is told of each of the browser's own
	Failure             error                            // that the page is there to explain: it is the browser's own
	onSocket            func(SocketEvent)                // is told of the web sockets, in place of those that watch the page
	onIssue             func(Issue)                      // is told of each issue, for the page around a frame
	// Prepare, if set, runs in the page's empty script engine before its own scripts
	// do: a page of the browser itself gets its functions there. Frames don't have it.
	Prepare func(*Page) error
	// Begins, if set, is told of the page before its first script runs, on the goroutine
	// that has it, for the developer tools. What it returns, if not nil, is told when the
	// load gives the page to its owner (OnLive, or as its result), or with false that it won't.
	// Frames don't have it.
	Begins     func(*Page) (live func(bool))
	targets    *targets      // of the page around a frame of its site, which shares them
	outermost  *targets      // of the tab's page, for a frame of another site
	inspected  *Inspected    // that frame
	request    string        // see Page.Request; for a frame
	frameCount *atomic.Int32 // frames in the tab; nil for its page
	joint      *joint        // as frameCount
	onStep     func(*Page)   // see Page.step

	// AsyncImages makes LoadHTMLWithOptions return once HTML, CSS and layout
	// are ready, without waiting for <img> and CSS background-image
	// downloads. They stream in on a bounded background pool; the page's
	// owner picks them up in ConsumeDOMChanged / Tick / LayoutBox
	// (ApplyAsyncImages). Page.Close cancels them.
	AsyncImages bool
	// Motion has transitions and animations move from the start, as
	// Page.ShowMotion does later. The page must be ticked then.
	Motion bool
	// OnUpdate is called (debounced, from a background goroutine) when async
	// images are ready to attach, and once when the stream ends. It should
	// only wake the owner's frame loop.
	OnUpdate func()
	// Incoming, if not nil, is where the markup comes from: a document that is still
	// coming in (Incoming.Begin).
	Incoming *Incoming
	// OnLive is called when the page can be shown but its load goes on: a script
	// has to come first, or the page has yet to settle. The page is its owner's
	// from then on, although the load goes on. What that does to the page it hands
	// to the function OnLive returns, which runs it where the owner uses the page,
	// waits for its end, and reports false if the page is gone. Nil: the owner
	// doesn't want it any more, and it is the loader's to close.
	OnLive func(*Page) func(do func()) bool
	// onLoad is told when the page of a frame has had its load event.
	onLoad func()
	// PixelRatio is how many pixels of the screen make a CSS px, which scripts,
	// media queries and pictures in several sizes go by; 0 is 1.
	PixelRatio float64
	// Emulation, if not nil, is another device that the page is to be on (Page.Emulate).
	Emulation *Emulation
	// Where, if not nil, tells of the screen that the page is on. Any goroutine may ask.
	Where func() Display
	// Load, made from the context of the load, ends the loading of what the
	// document names (its sheets, scripts, pictures and frames) while the page
	// lives on: the stop button. Nil: only the end of the page ends it.
	Load context.Context
	// Engaged, if not nil, says of the site of a page that the user often plays
	// media there. Then only such a page may play sound before the user has
	// clicked in it, as in Chromium. If nil, all may.
	Engaged func(*url.URL) bool
	// OnHeard is called, on the page's goroutine, when a film or a sound has been
	// heard for long enough to count for that.
	OnHeard func()
	// OnCopy is called, on the page's goroutine, with what a script puts on the
	// clipboard. If nil, no script can.
	OnCopy func(text string)
	// Icons, if set, has the page load its site's icon (Page.Icon), as Chromium
	// does for a page in a tab. The pages of a browser share it.
	Icons *Icons
	// Spawn starts fn on a goroutine accounted to the caller's Proc. The
	// context passed to fn ends when that goroutine should stop. Nil uses a
	// plain goroutine (library and tool callers without a Proc).
	Spawn func(fn func(context.Context))
}

// Result is a rasterized page.
type Result struct {
	Image    *image.NRGBA
	URL      string
	Warnings []string
}

// Page is a loaded document: its DOM, the computed styles of every element,
// decoded images/canvases, and optional live JavaScript runtime.
type Page struct {
	notes       []ConsoleEntry // what the browser itself says (see WatchNotes)
	notesGone   int
	unread      map[string]string // the requests of failedload.go, by address
	noteWatch   map[int]func(ConsoleEntry)
	noteWatches int

	holder            *Page // the page that shows this one in heldIn, if their scripts can use each other
	heldIn            *dom.Node
	shownIn           [9]float64 // where that was, and what of it could be seen
	URL               string     // after redirects
	Doc               *dom.Node
	Base              *url.URL
	Styles            map[*dom.Node]*css.Style
	Replaced          map[*dom.Node]image.Image
	parked            byNode[image.Image] // of elements outside the document
	hadImages         sync.Map            // by address (imageKey), the hashes of the pictures that the page has loaded
	loadHolds         int                 // see holdLoad
	loaded            bool
	loadOver          atomic.Bool                                 // loaded, for the workers
	parsedTo          [2]int32                                    // where the document ends (dom.Stream.Place)
	settling          bool                                        // the browser settles a promise
	pictures          map[weak.Pointer[dom.Node]]*fetch.Initiator // see pictureAsked
	press             press
	other             press // of the middle or right button
	sel               selection
	lights            lights
	misspelled        []*Misspelled
	edits             byNode[*edit]
	key               keyNow
	blobs             map[string]bool                   // the addresses scripts made for blobs and still hold
	keyPressed        *dom.Node                         // the space bar is down on it
	wheelHeard        byNode[WheelHeard]                // who listens for the wheel; nil is the window
	Held              Held                              // the keys that are down while the mouse does something
	Extend            bool                              // the next press takes the selection to where it is (Shift)
	Clicks            int                               // which one the next press is in its place, if a client says so; 0 counts them
	NewTab            bool                              // the press or release has the keys that open links in a new tab
	broken            map[weak.Pointer[dom.Node]]string // the src of pictures that failed
	chosen            map[weak.Pointer[dom.Node]]string // the file of each picture that has several
	imageEvents       imageEvents
	docInfo           atomic.Pointer[docInfo] // for docSeen
	bodyPolicy        string                  // the referrer policy of a <meta> outside the head
	readable          readableImages
	moving            movingPictures
	Title             string
	Warnings          []string
	Runtime           *js.Runtime
	JSDOM             *js.DOM
	Console           []ConsoleEntry
	Network           []NetworkEntry
	JSErrors          []error
	ScriptsRun        int
	PendingNav        string
	PendingNavReplace bool
	PendingPost       *FormSubmission
	sending           []*sending // to frames
	PendingReload     bool
	holdScroll        bool             // see HoldsScroll
	pendingNavPush    bool             // PendingNav makes a new entry in any case
	pendingWhy        string           // the protocol's reason for it
	frameWhy          string           // that for the frame that is sent somewhere next
	pendingBy         *fetch.Initiator // who has asked for PendingNav, until Referral says it
	refresh           refresh
	loadEnded         bool                     // the load event is over
	leaveHeard        *atomic.Bool             // a script hears of beforeunload; shared with the frames
	kept              atomic.Pointer[kept]     // see Keep; nil: it isn't
	back              atomic.Pointer[CameBack] // see SetBack
	unwatchKept       func()
	cameWell          bool        // the document is the answer 200 to a GET
	live              atomic.Bool // it has had what a page with no-store isn't kept with
	left              bool        // the page has been told of pagehide
	askedLeave        bool        // and before that of beforeunload
	URLDirty          bool
	history           *History // of the tab
	steps             []HistoryStep
	atAddress         bool              // a javascript address is at work: the page opens its document itself
	halted            bool              // window.stop was called before the load event
	telling           bool              // a frame of it has its load event, inside of a script
	composing         composing         // what an input method writes
	bound             map[*dom.Node]int // how often an iframe was sent somewhere
	dropped           bool              // the load of a frame ends that has no event, see fetchFrame
	ScrollFree        bool              // a script restores the scroll position itself
	targeted          []*dom.Node       // what matches :target
	DevToolsRev       uint64

	// turn, in a frame whose scripts and those of the page around it may use
	// each other, runs something on the goroutine of that page and waits for it.
	// From its first script on, nothing else may touch the frame. It reports
	// false if the frame has been taken away before.
	turn   func(func()) bool
	onLive func(*Page) func(func()) bool // Options.OnLive, until it is called
	onLoad func()                        // Options.onLoad
	turned bool                          // a frame has just had its turn
	liveTo atomic.Bool                   // it was

	dragState
	steers steers

	devtoolsMu          sync.Mutex
	fetchMu             sync.Mutex
	fetchCancels        map[int]context.CancelFunc
	lastTurn            *fetch.Order           // of the last request of a script, if the tools listen
	readings            map[int]*fetch.Reading // answers that the page hasn't read to the end, for the developer tools
	squeezers           map[int]*squeezer      // the compression streams that are open, by number
	squeezed            int                    // the last of the numbers
	answers             map[int]*answer        // to scripts' requests under way; the page's goroutine only
	sockets             map[int]*socket
	eventStops          map[int]context.CancelFunc // of each EventSource
	hosts               *swHub                     // p is never shown, and only there for service workers of this hub
	sw                  atomic.Pointer[swHub]      // set once p is one of its clients
	came                *arrived                   // how its document did; nil if there is nothing to tell
	visit               string                     // Options.Visit
	unseen              atomic.Bool                // hidden, for other goroutines
	rtc                 *webrtc.Manager
	sound               SoundFunc
	fed                 map[*dom.Node]*elementFeed // the media elements that an AudioContext plays
	openFloat           func(*Float) bool          // Options.Float
	noFloat             bool
	noKeys              bool
	float, nextFloat    *Float // the small window, and one that is being opened (float.go)
	floatJS             value.Value
	soundDelay          time.Duration
	soundClock          func() time.Duration
	videoDecoder        VideoDecoderFunc
	filePicker          ChooseFilesFunc
	fileTakers          fileTakers
	choosing            bool // the dialog is open
	noVP9               bool
	tabbedOut           bool               // Tab went past the end of this page, which is in a frame
	canFull, full       bool               // whether the page can have the full screen, and asks for it
	fullSize            sizeState          // of the window, for the full screen
	fullUp              func(on bool) bool // Options.onFull
	wakeLocks           atomic.Int32       // active Screen Wake Lock sentinels held by the page
	onFocus             func()             // in a frame, while it is pressed in: takes the focus
	mediaLog            func(string)
	mediaTold           MediaLog // of the tab's page
	mediaKeys           *MediaKeys
	mediaKeyed          mediaKeyed // what mediaKeys was told
	failedNotes         int        // failed requests told to it
	mediaEls            *mediaHost
	canvasIDs           map[weak.Pointer[dom.Node]]int // of their bitmaps (js.Runtime.CanvasImage)
	metMedia            byNode[bool]                   // video and audio elements told to media.js
	newMedia            bool                           // some were not told yet
	registered          map[string]css.Property        // by CSS.registerProperty
	webFonts            []webFontSrc                   // the @font-face rules, by their number in fonts
	scriptFonts         map[int]*scriptFont            // FontFace objects, by their key
	fontMu              sync.Mutex
	fontsIn             []func()             // the fonts that came, to take on the page's goroutine; guarded by fontMu
	passwordsSeen       byNode[bool]         // see passwordNotes
	formsThere          bool                 // see FormsThere
	fontFiles           map[string]*fontFile // by address; guarded by fontMu
	onUpdate            func()               // calls updated; nil without Options.OnUpdate
	update              func()               // Options.OnUpdate
	bindWebRTC          func(ctx context.Context, mgr *webrtc.Manager, pcID string) error
	media               MediaProvider
	captures            captures // of media
	canvasCaptures      []*canvasCapture
	rtcSend             atomic.Pointer[webrtc.Manager] // rtc, for what is captured
	nextConsoleID       int
	waits               atomic.Pointer[waited] // the synchronous request that a script waits for
	nextNetworkID       int
	fonts               *skia.Fonts
	urlImages           map[string]image.Image
	cssReferrers        map[string]cssReferrer // resolved CSS asset URL -> originating stylesheet URL & policy
	unshown             map[*dom.Node]int      // those whose styles have pictures that are fetched once they are shown, in their order
	unshowns            int                    // counts them
	pictured            bool                   // the pictures that styles had at first have been asked for
	attemptedImages     map[string]bool        // the pictures of backgrounds and masks that have been asked for
	toldData            map[string]bool        // see tellsOnce
	sheets              sheets
	fetcher             *fetch.Fetcher
	store               *settings.Store
	passwords           Passwords
	passkeys            *passkeys
	markup              map[int]*markupStream // what scripts stream into the page (sethtml.go)
	markups             int
	logins              logins
	answered            atomic.Int64 // requests of scripts that went well
	origin              string
	files               bool        // it is a file, or is written in one: see storageKey
	policyHeaders       http.Header // see Security
	respRefPolicy       string      // from the document response; <meta name=referrer> overrides it
	referrer            string      // as scripts see it
	reports             *reportsOf  // see reporting.go
	ctx                 context.Context
	asker               *fetch.Asker // what its requests tell of its screen
	cookies             map[string]string
	localStorage        map[string]string
	sessionStorage      map[string]map[string]string
	srcdoc              bool
	blank               bool // see Options
	broadcast           *BroadcastBus
	scriptCache         *v8.ScriptCache
	win                 *Window
	isolation           isolation
	coop                string       // its Cross-Origin-Opener-Policy, for win
	usedAt              atomic.Int64 // the last click or key that no window was opened with; 0: none
	lastUsed            atomic.Int64 // the last click or key
	everUsed            atomic.Bool
	uses                atomic.Int64 // how often, for close watchers
	usedBefore          bool         // see use
	ruled, engaged      bool         // there is a rule for sound; Options.Engaged of the page
	given               bool         // a frame, which may do what the page around it may
	above               func() bool  // whether that page may play sound
	onUsed              func(origin string)
	onHeard             func()
	onCopy              func(string)
	onSpend             func() // tells the page around it that a click is spent
	boundPopups         bool   // see Options
	noPopups            bool   // its sandbox forbids them
	dialogs             dialogs
	noDownloads         bool       // as well
	frameAllow          string     // the allow attribute of the frame that it is in
	asks                *asks      // see Permissions
	dropper             func()     // ends the picking of a color; see openDropper
	lead                leading    // whether it may send the whole tab elsewhere
	hidden              bool       // see SetHidden
	frozen              bool       // see Freeze
	finding             *finding   // see Find
	behind              bool       // what SetHidden was last told
	unfocused           bool       // nothing here has the focus, whatever is the active element
	keysAway            bool       // the opposite of what SetFocused was last told
	focusAt             *dom.Node  // what has the focus, or would have it
	quiet, away         bool       // see quietAway and frameAway
	unshownFrame        bool       // see setUnshown
	frameName           *frameName // nil: not in a frame
	own                 *ownView
	csp                 fetch.CSPs
	cspAt               map[*dom.Node]int    // how many of csp there were when the parser came to it, if not all
	metaRead            map[*dom.Node]bool   // the metas of scripts whose policies are in csp
	trustedCode         map[*dom.Node]string // what the scripts run, where that was decided already (scriptCode)
	evalAllowed         bool
	scriptNonce         string             // of the last script with one: the modules it imports have it too
	violations          []*fetch.Violation // to tell the page of; guarded by devtoolsMu
	issues              issues             // for the developer tools
	cookiesTold         []string           // that a script read, in a frame of another site: see scriptReadsCookies
	sharedMade          bool               // see sharingIssue
	styleSeen           byNode[styleCheck]
	attrs               givenTo
	scroll              scrolling
	lazy                lazyLoads
	frames              map[*dom.Node]*frame       // what the iframes show
	framed              map[*dom.Node]*frameRecord // the frames as the developer tools know them
	outer               *Page                      // see outermost; nil for p itself
	TestAddresses       TestAddresses              // of the outermost page, nil unless the developer tools have some
	framesMade          int
	newFrames           bool   // the parser has brought iframes since framesBegin
	mimeType            string // of the answer that brought it
	fitting             bool   // fitFrames runs
	stylesDirty         bool
	styler              *css.Styler
	opened              time.Time
	svgUses             bool // an svg shows parts of others
	svgsDirty           bool // syncInlineSVGs has work before the next layout
	boxes               *layout.Index
	boxesOf             *layout.Box
	boxesMoved          bool          // since boxes was made, by a transform
	imageSlots          chan struct{} // bounds the downloads loadScriptImage starts
	tickScrolled        [2]float64    // where the page knows the window to be
	menu                *openMenu     // the drop-down that is open
	player              *playerMenu   // the menu of a video or sound that is open
	playerShut          *dom.Node     // whose menu the last press closed
	playerFocus         playerPart    // of the controls of the element that has the focus
	playerHot           *dom.Node     // whose controls the mouse is over
	playerPanel         bool          // it is at the height of the buttons
	typed               typeahead
	boxDirty            bool
	frameDirty          bool
	drawings            int // see Drawn
	dirtyWhy            string
	retexted            []*dom.Node               // what TextChanged was told of since the last styles
	rekidded            []*dom.Node               // what KidsChanged was told of since then
	shifted             float64                   // TakeShift
	darkened            map[*css.Style]*css.Style // what shownStyles has made of Styles
	svgCache            map[*dom.Node]svgState
	svgHits             svgHits // see svgPart
	lastBox             *layout.Box
	fitted              *layout.Box // what the containers have their room from
	refit               bool        // it changed since
	underStale          bool        // and since lookUnder
	underNew            bool        // it found something else under the mouse
	roomTry             int         // how often layoutPage has begun again for them
	lastWidth           float64
	lastFocused         *dom.Node
	viewportW           float64
	ratio               float64 // see SetPixelRatio
	where               func() Display
	display             Display  // the last answer of where
	emu                 emulated // see Emulate
	shownAs             atomic.Pointer[shownAs]
	noImages            atomic.Pointer[[]string] // Emulation.NoImages
	tapping             bool                     // see fingerUp
	PointerType         string                   // what scripts take the mouse for, if not for one
	fingers             map[int]*finger          // that are down, by their IDs
	fingersIn           map[int]fingerIn
	fling               *fling // of the last one
	shownBy             shownBy
	firsts              []fetch.FirstScript // see runFirsts
	readsFirsts         bool                // see AwaitsFirsts
	resized             bool                // its scripts are still to hear of a new size
	viewportH           float64
	scrollX             float64
	spot                spot
	ShownBy             float64 // the ShownScale(1) that the window's sizes are for: a pinch may have changed it since
	pinch               pinch
	Glass               *Glass // where the mouse is that a call is about, if the window says so
	pinned              bool   // what is fixed to the window has been moved by scrollX
	scrollY             float64
	skipExternalScripts bool
	wallClock           bool
	opaque              bool   // a sandbox whose origin is no other's
	secure              bool   // a secure context (isSecureContext)
	space               string // the address space of where it came from: loopback, local or "" for public
	noJS                bool   // a sandbox without scripts
	scriptsForbidden    bool   // by the person (sitekinds.go)
	scriptsRefused      bool
	parsing             bool                 // the scripts of the document run
	held                []heldPart           // what follows the script that the parser waits for
	heldSheets          map[*dom.Node]*sheet // in there
	arriving            *arriving            // the parser, until all of the document has come
	end                 textEnd              // where the parser is with all that has come
	scanned             scanned
	turns               map[*dom.Node]*turn // see lineUp
	icons               *Icons
	icon                iconState
	opensBody           func() // openBody, once scripts run

	shut    map[*dom.Node]bool // the iframes whose document can't be shown
	leaving []*frame           // of iframes that a script has taken out, until it is safe to close them
	area    area               // the caret in what is edited of the page
	bubble  *bubble            // what is wrong with a field
	imageAt [2]int             // where in it the picture that sends a form was clicked
	entered struct {           // a field that the person writes in, with its text before
		n    *dom.Node
		text string
		same bool // the person has put it back
	}

	written                               []*dom.Node        // scripts that document.write has made meanwhile
	byScript                              bool               // document.open made the document anew
	badSrcsets                            map[[2]string]bool // whose faults the console has
	otherLocals                           bool               // the switch for local fonts was used since the font rules were declared
	darkMode                              bool
	darkModeSet                           bool
	modules                               moduleFiles
	names                                 moduleNames
	unwatchCookies                        func()
	unwatchLoad                           func() bool // no longer ends scripts when the load is stopped
	cameFrom                              *url.URL    // before pushState; nil: p.URL
	timingMu                              sync.Mutex
	downloads                             []download // that the scripts have yet to be told of
	seen                                  seen
	looks                                 looks
	flash                                 flashing
	shifts                                shifts
	told                                  map[string]toldOf // the downloads that the scripts were told of
	fontsComing                           int
	fontsAsked                            bool            // document.fonts.ready waits
	fontsTold                             []fontNews      // what scripts have yet to be told
	arrival                               http.Header     // of the answer that brought the document
	answer                                *fetch.Response // see Options.Answer
	incoming                              *Incoming       // see Options.Incoming
	baseFrom                              *url.URL        // the base address without an element base
	watchers                              map[any]func()  // see Watch
	pending                               tasks           // scripts that are to run
	breaks                                Breaks
	warns                                 map[any]warned // see WarnOf
	hearing                               []func()       // what Breaks gave for the listeners that run
	ports                                 *portHub       // see hub
	inbox                                 inbox
	idb                                   *idb.Hub     // what indexedDB asks, see idbHub
	charset                               string       // the document's encoding, "" for UTF-8
	idbWaits                              map[int]bool // transactions that have not started
	bucket                                string       // see EnterBucket
	workers                               map[int]*worker
	lastWorker                            int
	self                                  *worker             // that this page is the inside of
	boss                                  *Page               // that hears of what happens in it, for a worker
	spec                                  *speculation        // nil without speculation rules
	prefetched                            map[*dom.Node]bool  // links that prefetchAlone started
	slows                                 *js.Slower          // see slower
	atHead                                *dom.Node           // the links in the headers of the document
	readied                               map[string]*readied // by address
	preloadUse                            preloadUse
	aheadTurn                             *turn // of the last link that prefetches
	parentPostMessage                     func(dataJSON, targetOrigin string, led *v8.Sent)
	iframeDepth                           int
	frameIn                               *Page // the page around it, if it is in a frame
	around                                []string
	ancestors                             []string // the origins of the pages around it, the nearest first
	maker                                 *url.URL // where the page around it came from
	first                                 bool     // see Options.ByBrowser; the first page of its window
	place                                 *tabWindow
	onConsole                             func(level, text, source string) // is told of each line of the console
	onNote                                func(ConsoleEntry)               // is told of each of the browser's own
	prepare                               func(*Page) error                // see Options.Prepare
	onBegins                              func(*Page) func(bool)           // see Options.Begins
	begun                                 func(bool)                       // what that returned
	manifest                              siteManifest
	request                               string            // see Request
	onSocket                              func(SocketEvent) // see Options.onSocket
	onIssue                               func(Issue)       // has the issues instead, those of a frame
	socketWatch                           socketWatch
	Tools                                 any   // of the developer tools that are open: what they share
	Failure                               error // see Options.Failure
	frameCount                            *atomic.Int32
	life                                  life
	trace                                 *trace.Page        // what the Performance panel records; nil: nothing
	staleTold                             [2]*trace.Recorder // see traceStale
	largestOf                             [2]int             // see traceLargest
	drawn                                 framesDrawn
	moments                               [2]time.Time // see Moments
	largests                              int          // candidates that a recording was told of
	joint                                 *joint
	onStep                                func(*Page)
	top                                   *url.URL // the page in the address bar
	motions                               motions
	upgrades                              atomic.Bool // csp.Upgrades, for any goroutine
	crossSiteFrame                        bool        // this page is, or is inside, another site's frame
	limited                               bool        // gets no cookies of other sites: the developer tools want it (fetch.LimitsCookies)
	spawn                                 spawnFunc
	async                                 *asyncImages
	load                                  context.Context            // see loading
	shown                                 bool                       // the load has returned
	scriptPrefetch                        map[*dom.Node]*scriptFetch // during runDocumentScripts
	parserScripts                         map[*dom.Node]bool         // those of the document that wait for their turn; runScripts
	scriptImports                         map[*dom.Node]*moduleWalk  // of modules, as above
	hovered, focusOn, focusShown, focusIn []*dom.Node                // what has these states
	pressed                               []*dom.Node                // what the mouse button is held on, and what that is in
	ring                                  focusRing                  // whether the focus shows
	pointer                               pointerState               // native mouse position and hover target

	targets   *targets   // see targets.go; nil in a page that is never shown
	inspected *Inspected // the frame it is in, if that is of another site

	forFrame    *frame // that it is for, in the page around; see engines.go
	frameOf     *Page
	seat        seat
	numbers     *v8.Numbers // of the scripts here and in the frames
	engineWatch []*func(sub *Page, came bool)
	frameSaid   []*js.Message
}

// Render loads raw (an http(s) URL, a file URL, or a filesystem path) and
// returns a PNG-ready image.
func Render(ctx context.Context, raw string, opt Options) (*Result, error) {
	p, err := LoadWithOptions(ctx, raw, opt)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	width := opt.ViewportWidth
	if width <= 0 {
		width = DefaultViewport
	}
	return &Result{URL: p.URL, Warnings: p.Warnings, Image: paint.Paint(p.Layout(width), width)}, nil
}

// Layout lays the page out at the given viewport width.
func (p *Page) Layout(width float64) *layout.Box {
	return p.LayoutFocused(width, nil)
}

// LayoutFocused lays the page out with optional focused form element for caret/focus ring.
func (p *Page) LayoutFocused(width float64, focused *dom.Node) *layout.Box {
	p.ApplyAsyncImages()
	p.FlushCanvases()
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	if p.svgsDirty {
		p.syncInlineSVGs()
	}
	p.sortPictures()
	p.showFrames()
	var box *layout.Box
	for range roomTries {
		p.useScreen()
		box = layout.LayoutWithFocus(p.Doc, p.shownStyles(), p.Replaced, p.fonts, width, focused)
		if !p.fitContainers(box) {
			break
		}
		p.refreshStyles()
	}
	p.scrollBoxes(box)
	p.loadWebFonts()
	return box
}

// Load fetches raw and everything the page needs to be laid out: style
// sheets, images, scripts, and WebAssembly canvases. f may be nil.
func Load(ctx context.Context, raw string, f *fetch.Fetcher) (*Page, error) {
	return LoadWithOptions(ctx, raw, Options{Fetcher: f})
}

const maxClientRedirects = 5

// LoadWithOptions fetches raw and loads it with opt. If the loaded document
// immediately initiates a client-side navigation during initial load/settle
// (via location.replace/assign/href, location.reload, or an immediate
// <meta http-equiv="refresh" content="0;url=...">), LoadWithOptions follows
// it up to maxClientRedirects hops using the same Fetcher (preserving cookies)
// and retains the prior hops' Network entries in chronological order.
func LoadWithOptions(ctx context.Context, raw string, opt Options) (*Page, error) {
	abs, err := NormalizeURL(raw)
	if err != nil {
		return nil, err
	}
	if emptyPage(abs) {
		return LoadHTMLWithOptions(ctx, abs, "", opt)
	}
	f := opt.Fetcher
	if f == nil {
		f = fetch.New()
	}
	opt.Fetcher = f
	if at, source := strings.CutPrefix(abs, "view-source:"); source {
		if at, err = NormalizeURL(at); err != nil {
			return nil, err
		}
		res, err := f.Get(ctx, at)
		if res == nil || err != nil && len(res.Body) == 0 {
			return nil, err
		}
		return LoadSource(ctx, at, res, opt)
	}
	ask := opt.Emulation.Context(ctx, opt.screen())
	if f.Mode().Bool("preference.https_only_mode_enabled") {
		ask = fetch.WithUpgrades(ask)
	}
	var priorNet []NetworkEntry
	var navReferrer, navOrigin, again string
	alone := false
	for hop := 0; ; hop++ {
		hopOpt := opt
		if hop > 0 {
			hopOpt.ReferrerPolicy = ""
			hopOpt.Referrer = navReferrer
		}
		start := time.Now()
		came := newArrived(NewIncoming(), start)
		hopOpt.came = came
		ask := came.steps.watch(ask)
		var res *fetch.Response
		if navOrigin != "" {
			res, err = f.Do(ask, fetch.Request{
				Method:          http.MethodGet,
				URL:             abs,
				Mode:            "navigate",
				Dest:            "document",
				Referrer:        navReferrer,
				InitiatorOrigin: navOrigin,
				Unasked:         alone,
				Cache:           again,
				Visit:           opt.Visit,
			})
		} else {
			first := fetch.Request{Method: http.MethodGet, URL: abs, Cache: opt.Cache, Visit: opt.Visit}
			if hop == 0 && opt.Referrer != "" {
				first.Mode, first.Dest, first.Referrer = "navigate", "document", opt.Referrer
			}
			res, err = f.Do(ask, first)
		}
		came.in.end(res, err)
		dur := time.Since(start)
		var se *fetch.StatusError
		if err != nil && !(errors.As(err, &se) && res != nil && len(res.Body) > 0) {
			return nil, err // an HTTP error with a body shows the server's page, like a browser
		}
		docURL := abs
		if res.URL != "" {
			docURL = res.URL
		}
		if pu, perr := url.Parse(docURL); perr == nil && (pu.Scheme == "http" || pu.Scheme == "https") && pu.Path == "" {
			pu.Path = "/"
			docURL = pu.String()
		}
		if hopOpt.ReferrerPolicy == "" && res.Header != nil {
			hopOpt.ReferrerPolicy = res.Header.Get("Referrer-Policy")
		}
		markup := hopOpt.ShowAnswer(res.Header, docURL, res.Body)
		hopOpt.Answer = res
		page, loadErr := LoadHTMLWithOptions(ctx, docURL, markup, hopOpt)
		if page != nil {
			status := res.StatusCode
			if status == 0 {
				status = 200
			}
			errMsg := ""
			if err != nil {
				errMsg = err.Error()
			}
			docEntry := NetworkEntry{
				Kind:       "document",
				Method:     "GET",
				URL:        docURL,
				Status:     status,
				DurationMS: dur.Milliseconds(),
				Bytes:      len(res.Body),
				Error:      errMsg,
				ResBody:    previewText(string(res.Body), 2048),
				Referer:    navReferrer,
			}
			page.PrependNetwork(docEntry)
		}
		nextURL := ""
		if page != nil && loadErr == nil && ctx.Err() == nil && hop < maxClientRedirects && opt.Begins == nil { // else who shows it does that
			nextURL = page.initialClientRedirect()
		}
		if nextURL == "" {
			if page != nil && len(priorNet) > 0 {
				page.prependNetworkSlice(priorNet)
			}
			return page, loadErr
		}
		priorNet = append(priorNet, page.NetworkSnapshot()...)
		from := page.Referral(nextURL, nil)
		navReferrer, navOrigin, alone = from.Referrer, from.Origin, from.Alone
		if again = ""; page.PendingNav == "" && page.PendingReload {
			again = "no-cache"
		}
		page.Close()
		abs = nextURL
	}
}

// initialClientRedirect returns the resolved target URL if the document
// triggered an immediate navigation during initial load (location.replace /
// assign / href, location.reload, or <meta http-equiv="refresh" content="0;url=...">).
func (p *Page) initialClientRedirect() string {
	if p == nil {
		return ""
	}
	if nav := strings.TrimSpace(p.PendingNav); nav != "" {
		resolved, err := p.Resolve(nav)
		if err != nil {
			return ""
		}
		if u, err := url.Parse(resolved); err == nil && (u.Scheme == "http" || u.Scheme == "https" || (u.Scheme == "file" && p.Base != nil && p.Base.Scheme == "file")) {
			return resolved
		}
		return ""
	}
	if p.PendingReload && p.URL != "" {
		return p.URL
	}
	if p.Doc != nil {
		if target := findImmediateMetaRefresh(p.Doc); target != "" {
			resolved, err := p.Resolve(target)
			if err == nil && resolved != p.URL {
				if u, err := url.Parse(resolved); err == nil && (u.Scheme == "http" || u.Scheme == "https" || (u.Scheme == "file" && p.Base != nil && p.Base.Scheme == "file")) {
					return resolved
				}
			}
		}
	}
	return ""
}

// findImmediateMetaRefresh parses <meta http-equiv="refresh" content="..."> per
// HTML §4.2.5.3 and returns the target URL when the delay is 0 seconds.
func findImmediateMetaRefresh(doc *dom.Node) string {
	var found string
	doc.Walk(func(n *dom.Node) {
		if found != "" || n.Type != dom.TypeElement || n.Tag != "meta" {
			return
		}
		if !strings.EqualFold(strings.TrimSpace(n.Get("http-equiv")), "refresh") {
			return
		}
		content := strings.TrimSpace(n.Get("content"))
		if content == "" {
			return
		}
		// Parse leading integer/float seconds.
		i := 0
		for i < len(content) && ((content[i] >= '0' && content[i] <= '9') || content[i] == '.') {
			i++
		}
		if i == 0 {
			return
		}
		sec, err := strconv.ParseFloat(content[:i], 64)
		if err != nil || sec > 0 {
			return
		}
		rest := strings.TrimSpace(content[i:])
		if len(rest) == 0 {
			return
		}
		if rest[0] == ';' || rest[0] == ',' {
			rest = strings.TrimSpace(rest[1:])
		}
		if len(rest) >= 4 && strings.EqualFold(rest[:4], "url=") {
			rest = strings.TrimSpace(rest[4:])
		}
		if len(rest) >= 2 && ((rest[0] == '"' && rest[len(rest)-1] == '"') || (rest[0] == '\'' && rest[len(rest)-1] == '\'')) {
			rest = strings.TrimSpace(rest[1 : len(rest)-1])
		}
		if rest != "" {
			found = rest
		}
	})
	return found
}

// LoadHTML builds a Page from markup already in hand, as if it had been
// fetched from pageURL (which resolves its links and subresources).
func LoadHTML(ctx context.Context, pageURL, markup string, f *fetch.Fetcher) (*Page, error) {
	return LoadHTMLWithOptions(ctx, pageURL, markup, Options{Fetcher: f})
}

// LoadHTMLWithOptions builds a Page from markup with opt.
func LoadHTMLWithOptions(ctx context.Context, pageURL, markup string, opt Options) (*Page, error) {
	abs := pageURL
	f := opt.Fetcher
	if f == nil {
		f = fetch.New()
	}
	u, err := url.Parse(abs)
	if err != nil {
		return nil, err
	}
	markup = strings.TrimPrefix(markup, "\uFEFF")
	came := opt.inTime(ctx, u, markup) // see steers
	var doc *dom.Node
	if opt.Window != nil && emptyPage(abs) && opt.origin == "" && !opt.ByBrowser {
		opt.base, opt.origin = opt.Window.blank()
	}
	policies := opt.documentPolicies(ctx, u)
	jsRule := opt.siteAsks(u, false).told(JavaScript)
	forbidden := jsRule == "denied" || jsRule == "" && opt.Fetcher != nil && opt.Fetcher.Mode().Get("site_permission.javascript") == "block"
	opt.NoJS = opt.NoJS || forbidden
	var a *arriving
	parsed := clock.Now()
	if opt.Incoming != nil {
		a = &arriving{in: opt.Incoming, parse: dom.NewStream(!opt.NoJS), sheets: map[*dom.Node]*sheetFetch{}}
		doc = a.firstPart()
		opt.Charset = opt.Incoming.charset
	} else if t := XMLType(opt.Header, u); IsPage(t, markup) || t != "" && opt.IframeDepth > 0 {
		doc = dom.ParseXML(markup, t)
	} else if opt.NoJS {
		doc, err = dom.ParseNoScript(markup)
	} else {
		doc, err = dom.ParseString(markup)
	}
	if err != nil {
		return nil, fmt.Errorf("content: parse: %w", err)
	}
	if opt.srcdoc && doc.Mode == html.ModeQuirks && !slices.ContainsFunc(doc.Children, func(n *dom.Node) bool { return n.Type == dom.TypeDoctype }) {
		doc.Mode = html.ModeNoQuirks
	}
	if opt.mime != "" {
		doc.Tag = opt.mime
	}
	doc.AttachShadowRoots()
	base := u
	if opt.base != nil {
		base = opt.base
	}

	if opt.Emulation != nil && opt.Emulation.NoJS {
		opt.NoJS = true
	}
	vw := opt.ViewportWidth
	if vw <= 0 {
		vw = DefaultViewport
	}
	vh := opt.ViewportHeight
	if vh <= 0 {
		vh = 600
	}
	// The origin is the document's: a <base> only says where links lead.
	origin := opt.origin
	if opt.Opaque {
		origin = "" // it has none, and keeps nothing
	} else if origin == "" {
		if origin = fetch.Origin(u); origin == "null" {
			origin = ""
		}
	}
	secure := !opt.insecure && (opt.IframeDepth > 0 || fetch.SecureContext(pageURL) || emptyPage(pageURL) && opt.Window != nil && opt.Window.openedBySecure())
	isolation, opener := opt.isolate(u, origin, secure)
	if opt.IframeDepth == 0 && opt.Window != nil && u != nil && u.Scheme != "about" && opener != "" && opt.Window.refuses() {
		return nil, &fetch.BlockedError{Reason: fetch.SandboxedOpener}
	}
	ctx = isolation.embedding(ctx, cmp.Or(origin, "null"))
	ask := opt.siteAsks(u, secure)
	ctx = ask.withAsk(ctx)
	ctx, asker := f.WithDocumentHints(ctx, u, opt.Header, opt.IframeDepth > 0, opt.frameAllow,
		fetch.Screen{Width: vw, Height: vh, Ratio: opt.PixelRatio, Dark: opt.DarkMode || css.DarkMode(), Calm: css.ReducedMotion()})
	if opt.Broadcast == nil {
		opt.Broadcast = NewBroadcastBus() // for this page, its frames and its workers
	}
	if !f.ClearsStorage() {
		opt.Broadcast.ClearsFor(f, opt.Store)
	}
	pks := cmp.Or(opt.passkeys, &passkeys{})
	if opt.Authenticators != nil {
		a := opt.Authenticators
		pks.base.Store(&a)
	}
	out := &Page{
		opened:              time.Now(),
		URL:                 abs,
		Doc:                 doc,
		Base:                base,
		Replaced:            map[*dom.Node]image.Image{},
		fonts:               skia.NewFonts(),
		fetcher:             f,
		store:               opt.Store,
		passwords:           opt.Passwords,
		passkeys:            pks,
		logins:              logins{look: true, after: opt.signed, tell: opt.onSigned},
		sessionStorage:      opt.SessionStorage,
		broadcast:           opt.Broadcast,
		scriptCache:         opt.ScriptCache,
		win:                 opt.Window,
		isolation:           isolation,
		history:             opt.History,
		ScrollFree:          opt.History.manual(),
		joint:               cmp.Or(opt.joint, new(joint)),
		onStep:              opt.onStep,
		ports:               opt.ports,
		onSpend:             opt.onSpend,
		noPopups:            opt.noPopups,
		boundPopups:         opt.boundPopups,
		noDownloads:         opt.noDownloads,
		lead:                opt.lead,
		hidden:              opt.Hidden,
		behind:              opt.Hidden,
		unfocused:           opt.Unfocused,
		keysAway:            opt.Unfocused,
		quiet:               opt.quiet,
		away:                opt.away,
		unshownFrame:        opt.unshownFrame,
		frameName:           opt.name,
		outer:               opt.outer,
		mimeType:            opt.mimeOf(),
		own:                 opt.view,
		bindWebRTC:          opt.BindWebRTC,
		update:              opt.OnUpdate,
		sound:               opt.Sound,
		soundDelay:          opt.SoundDelay,
		soundClock:          opt.SoundClock,
		videoDecoder:        opt.VideoDecoder,
		filePicker:          opt.ChooseFiles,
		noVP9:               opt.NoVP9,
		canFull:             opt.Fullscreen,
		openFloat:           opt.Float,
		noFloat:             opt.noFloat,
		noKeys:              opt.noKeys,
		fullUp:              opt.onFull,
		mediaLog:            opt.MediaLog,
		mediaKeys:           opt.MediaKeys,
		media:               opt.Media,
		origin:              origin,
		files:               !opt.Opaque && (opt.files || u != nil && u.Scheme == "file"),
		policyHeaders:       policyHeaders(opt.Header),
		respRefPolicy:       fetch.ParseReferrerPolicy(cmp.Or(opt.ReferrerPolicy, opt.Header.Get("Referrer-Policy"))),
		referrer:            seenFrom(opt.Referrer, u),
		ctx:                 ctx,
		asker:               asker,
		viewportW:           vw,
		ratio:               opt.PixelRatio,
		where:               opt.Where,
		viewportH:           vh,
		skipExternalScripts: opt.SkipExternalScripts,
		wallClock:           opt.WallClock,
		darkMode:            opt.DarkMode,
		darkModeSet:         opt.DarkMode,
		parentPostMessage:   opt.ParentPostMessage,
		iframeDepth:         opt.IframeDepth,
		frameIn:             opt.frameIn,
		around:              opt.around,
		ancestors:           opt.ancestors,
		maker:               opt.maker,
		first:               opt.ByBrowser && !opt.Window.HasLoaded(),
		place:               opt.place,
		onConsole:           opt.onConsole,
		onNote:              opt.onNote,
		onIssue:             opt.onIssue,
		onSocket:            opt.onSocket,
		Failure:             opt.Failure,
		prepare:             opt.Prepare,
		onBegins:            opt.Begins,
		targets:             opt.targets,
		inspected:           opt.inspected,
		request:             opt.requested(ctx, f, abs),
		frameCount:          cmp.Or(opt.frameCount, new(atomic.Int32)),
		opaque:              opt.Opaque,
		secure:              secure,
		charset:             opt.Charset,
		came:                opt.came,
		visit:               opt.Visit,
		spawn:               spawner(opt.Spawn),
	}
	if a == nil {
		out.end.add(markup)
	}
	if u := out.clientURL(); u != nil {
		out.space = fetch.HostSpace(u.Hostname())
	}
	if h := opt.History; h != nil && h.NotKept != "" {
		out.SetBack(&CameBack{Why: h.NotKept})
	}
	if out.targets == nil {
		out.targets = &targets{top: opt.outermost}
		if t, w := opt.inspected, opt.Window; t != nil {
			out.targets.of = t.ID
			if opt.outermost != nil {
				out.targets.tab = opt.outermost.tab
			}
		} else if w != nil {
			out.targets.of, out.targets.tab = w.ID, w.ID
		}
		if out.broadcast != nil {
			out.targets.all = &out.broadcast.parts
		}
	}
	out.targets.visits(origin)
	if out.joint.page == nil {
		out.joint.page = out
	}
	at := dom.TextEnd(markup)
	if a != nil {
		at[0], at[1] = a.parse.Reached()
	}
	out.seat = opt.seat
	out.traceStart(ctx, parsed, at)
	out.startsAs(opt.Emulation)
	out.steers.came = came
	out.srcdoc, out.blank = opt.srcdoc, opt.blank
	out.asks, out.noJS, out.scriptsForbidden = ask, opt.NoJS, forbidden
	out.dialogs = out.dialogsOf(&opt, u)
	out.logLoad("document")
	out.given = opt.given
	out.begins(&opt, u)
	if opt.OnUpdate != nil {
		out.onUpdate = out.updated
	}
	out.load, out.arrival, out.answer, out.incoming, out.cameWell = ctx, opt.Header, opt.Answer, opt.Incoming, opt.Good
	if opt.Load != nil {
		load, stop := context.WithCancel(ctx)
		out.load = load
		context.AfterFunc(opt.Load, stop)
	}
	if out.place == nil {
		out.place = newWindowTree()
	}
	out.forFrame, out.frameOf = opt.forFrame, opt.frameOf
	if opt.turn != nil {
		out.turn = func(do func()) bool { return opt.turn(out, do) }
	}
	out.readPolicies(policies, u)
	out.noticeHeaders(opt.Header)
	out.atHead = &dom.Node{Type: dom.TypeFragment, Children: headerLinks(opt.Header, out.documentURL())}
	out.checkAttrs(doc)
	out.readBase(base)
	if a != nil {
		a.base = base
		doc.Walk(func(n *dom.Node) { a.based = a.based || isBase(n) })
		out.arriving, out.end = a, a.end
	} else {
		at := strings.LastIndexByte(markup, '\n') + 1
		out.parsedTo = [2]int32{int32(strings.Count(markup, "\n")), int32(units(markup[at:])) + 1}
	}
	if opt.Window != nil {
		if out.sessionStorage == nil && opt.Window.tab == nil && !out.opaque {
			out.sessionStorage = opt.Window.session
		}
		opt.Window.enter(out, opener)
	}
	out.limited = fetch.LimitsCookies(ctx)
	if page, cross, ok := fetch.TopLevel(ctx); ok {
		out.top, out.crossSiteFrame = page, cross
	} else if origin != "" {
		out.top = base
	}
	out.bodyPolicy = metaPolicy(doc, doc.First("head"))
	out.docNow()
	out.noticeParsed(out.atHead)
	out.noticeParsed(doc)
	out.unseen.Store(opt.Hidden)
	// Scripts see the values on their way from the start in a page that will show them.
	out.moving.live, out.moving.stale = opt.OnLive != nil, true
	out.onLoad = opt.onLoad
	out.motions.shown = opt.OnLive != nil && !opt.Hidden && !css.ReducedMotion()
	out.enterSW("window", opt.control)
	out.beginReports(&opt, u)
	out.Title, _ = doc.Title()
	if !opt.NoJS && out.inspected.awaited() { // then nothing is asked for until it goes on
		if err := out.EnsureJS(); err != nil {
			return out, err
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
	type sheetItem struct {
		node   *dom.Node
		inline string
		file   *sheetFetch
	}
	type imgItem struct {
		node *dom.Node
		src  string
	}
	type preloadItem struct {
		node *dom.Node
		href string
		as   string
	}
	var sheetItems []sheetItem
	var imgItems []imgItem
	var preloadItems []preloadItem
	var staticIframes []*dom.Node
	var preconnectHrefs []string
	var line []queued
	scriptSrcSet := map[string]bool{}
	replaced := out.Replaced
	out.lazy.on = opt.AsyncImages && !opt.NoJS
	if opt.Motion {
		out.ShowMotion()
	}

	if out.own != nil {
		out.own.find(doc)
	}
	shadow := 0 // how many shadow trees around: their styles are their own
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil || ctx.Err() != nil {
			return
		}
		if n.ShadowRoot != nil {
			shadow++
			walk(n.ShadowRoot)
			shadow--
		}
		switch n.Tag {
		case "style":
			if isNonScreenMedia(strings.TrimSpace(n.Get("media"))) || shadow > 0 && !importsIn(out.styleText(n)) {
				break
			}
			if text := out.styleText(n); importsIn(text) {
				sheetItems = append(sheetItems, sheetItem{node: n, file: out.styleFetch(n, text)})
			} else {
				sheetItems = append(sheetItems, sheetItem{node: n, inline: text})
			}
		case "link":
			out.scanned.scan(n, false)
			out.loadManifest(n)
			rel := n.Get("rel")
			href := strings.TrimSpace(n.Get("href"))
			if href != "" && hasWord(rel, "stylesheet") {
				if shadow > 0 {
					break
				}
				if isNonScreenMedia(strings.TrimSpace(n.Get("media"))) {
					break
				}
				sheetItems = append(sheetItems, sheetItem{node: n, file: &sheetFetch{href: href}})
				line = append(line, queued{n: n})
			} else if hasWord(rel, "preload") {
				media := strings.TrimSpace(n.Get("media"))
				if isNonScreenMedia(media) || strings.TrimSpace(media) != "" && !out.screen().Matches(media) {
					break
				}
				as := strings.ToLower(strings.TrimSpace(n.Get("as")))
				target := href
				if target == "" && as == "image" {
					target = pick(parseSrcset(n.Get("imagesrcset")), out.screen().Sizes(n.Get("imagesizes")), out.PixelRatio(), nil).src
				}
				if target != "" && slices.Contains(preloads, as) {
					preloadItems = append(preloadItems, preloadItem{node: n, href: target, as: as})
					line = append(line, queued{n: n})
				}
			} else if href != "" && hasWord(rel, "modulepreload") {
				if _, ok := fetchOf(n); ok && out.matches(n) {
					preloadItems = append(preloadItems, preloadItem{node: n, href: href, as: "module"})
					line = append(line, queued{n: n})
				}
			} else if href != "" && (hasWord(rel, "preconnect") || hasWord(rel, "dns-prefetch")) {
				if resolved, err := out.Resolve(href); err == nil {
					preconnectHrefs = append(preconnectHrefs, resolved)
					if r := out.trace.On(); r != nil && hasWord(rel, "preconnect") {
						out.trace.Now(r, "LinkPreconnect", trace.Details, trace.Args{"data": trace.Args{"frame": out.trace.Frame(r), "node_id": out.nodeID(n), "url": resolved}})
					}
				}
			}
		case "img", "input":
			if !n.IsPicture() {
				break
			}
			if src := out.choosePicture(n); src != "" {
				out.scanned.scan(n, true)
				if out.loadsLater(n, src) {
					break
				}
				imgItems = append(imgItems, imgItem{node: n, src: src})
				line = append(line, queued{n: n})
			}
		case "image":
			if src := svgPictureSrc(n); src != "" && isSVGPicture(n) {
				imgItems = append(imgItems, imgItem{node: n, src: src})
				line = append(line, queued{n: n})
			}
		case "video":
			if poster := strings.TrimSpace(n.Get("poster")); poster != "" {
				out.scanned.scan(n, true)
				imgItems = append(imgItems, imgItem{node: n, src: poster})
				line = append(line, queued{n: n})
			}
		case "iframe":
			if strings.TrimSpace(n.Get("src")) != "" || n.Get("srcdoc") != "" {
				staticIframes = append(staticIframes, n)
			}
		case "script":
			out.scanned.scan(n, false)
			if src := strings.TrimSpace(n.Get("src")); src != "" {
				if resolved, err := out.Resolve(src); err == nil {
					scriptSrcSet[resolved] = true
				}
				line = append(line, queued{n: n})
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, n := range out.atHead.Children {
		if n.Get("rel") != "preload" || out.usable(n) {
			walk(n)
		}
	}
	walk(doc)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(preconnectHrefs) > 0 {
		f.Preconnect(fetch.WithAsk(out.withClient(ctx), nil), preconnectHrefs, func(fn func(context.Context)) { out.spawn(fn) })
	}

	out.lineUp(line)
	sheetHrefSet := map[string]bool{}
	var files []*sheetFetch
	for _, it := range sheetItems {
		if it.file != nil {
			it.file.from = out.from(it.node)
			files = append(files, it.file)
			if resolved, err := out.Resolve(it.file.href); err == nil && !it.file.inline {
				sheetHrefSet[resolved] = true
			}
		}
	}
	// Deduplicate identical image src URLs so repeated images fetch & decode once.
	imgByKey := map[string]*imageJob{}
	var imgJobs []*imageJob
	for _, it := range imgItems {
		key := it.src
		if resolved, err := out.Resolve(it.src); err == nil {
			key = resolved
		}
		j := imgByKey[key]
		if j == nil {
			j = &imageJob{ref: it.src, from: out.from(it.node)}
			imgByKey[key] = j
			imgJobs = append(imgJobs, j)
		}
		j.nodes = append(j.nodes, it.node)
	}

	// Deduplicate <link rel="preload"> items against already-queued sheets,
	// scripts, and images so each URL is fetched at most once.
	var activePreloads []preloadItem
	preloadSeen := map[string]bool{}
	for _, pl := range preloadItems {
		resolved, err := out.Resolve(pl.href)
		if err != nil || preloadSeen[resolved] {
			continue
		}
		preloadSeen[resolved] = true
		switch pl.as {
		case "style":
			if sheetHrefSet[resolved] {
				continue
			}
			activePreloads = append(activePreloads, pl)
		case "script", "module":
			if opt.SkipExternalScripts || scriptSrcSet[resolved] {
				continue
			}
			activePreloads = append(activePreloads, pl)
		case "image":
			if j := imgByKey[resolved]; j != nil {
				from := out.from(pl.node)
				if j.from.cors != from.cors || j.from.crossorigin != from.crossorigin { // the picture has no use for this one
					activePreloads = append(activePreloads, pl)
				} else if by := j.from.by; by != nil && !by.Preload {
					first := *by // it was the link that asked first
					first.Preload = true
					j.from.by = &first
				}
				continue
			}
			j := &imageJob{ref: pl.href, from: out.from(pl.node), preload: true}
			imgByKey[resolved] = j
			imgJobs = append(imgJobs, j)
		case "font", "fetch", "track":
			activePreloads = append(activePreloads, pl)
		}
	}

	// Overlap external <script src> prefetching with stylesheet fetching so
	// scripts do not wait behind a sequential stylesheet RTT waterfall.
	hasJS := !opt.NoJS && hasExecutableScripts(doc)
	if forbidden && hasExecutableScripts(doc) {
		out.refuseScript()
	}
	if !hasJS {
		out.prefetchAlone(out.atHead)
		out.prefetchAlone(doc)
	}
	if hasJS && !opt.SkipExternalScripts {
		out.prefetchExternalScripts()
		defer func() {
			if hasJS {
				out.take(func() { out.scriptPrefetch = nil })
			}
		}()
	}

	// Synchronous images download alongside stylesheets, and so do preloads,
	// which nothing waits for;
	// async images start next, and background images once the styles are known.
	var wg sync.WaitGroup
	if !opt.AsyncImages && len(imgJobs) > 0 {
		wg.Add(1)
		out.spawn(func(context.Context) {
			defer wg.Done()
			runPool(out.load, out.spawn, imageWorkers, len(imgJobs), func(ctx context.Context, i int) {
				img, err := out.fetchImageJob(ctx, imgJobs[i])
				if err != nil {
					imgJobs[i].warn = err.Error()
					return
				}
				imgJobs[i].img = img
			})
		})
	}
	if len(activePreloads) > 0 {
		froms := make([]fetchFrom, len(activePreloads))
		for i := range activePreloads {
			froms[i] = out.from(activePreloads[i].node)
			if l, ok := fetchOf(activePreloads[i].node); ok {
				froms[i].module = l.module
				out.ready(l, &froms[i])
			}
		}
		out.spawn(func(context.Context) {
			runPool(out.load, out.spawn, len(activePreloads), len(activePreloads), func(ctx context.Context, i int) {
				pl := activePreloads[i]
				dest, kind, accept, forceCORS := pl.as, pl.as, "*/*", false
				switch pl.as {
				case "style":
					kind = "stylesheet"
					accept = "text/css,*/*;q=0.1"
				case "font":
					forceCORS = true
				case "fetch":
					dest = "empty"
				case "module":
					dest, kind = "script", "script"
				}
				start := time.Now()
				b, meta, err := out.fetchSubresourceWithMeta(ctx, pl.href, dest, froms[i], accept, "", "", forceCORS)
				dur := time.Since(start)
				if meta.URL != "" && (strings.HasPrefix(meta.URL, "http://") || strings.HasPrefix(meta.URL, "https://")) {
					entry := NetworkEntry{
						Kind:       kind,
						Method:     http.MethodGet,
						URL:        meta.URL,
						Status:     meta.Status,
						Request:    meta.Request,
						DurationMS: dur.Milliseconds(),
						Bytes:      len(b),
						Referer:    meta.Referer,
						Origin:     meta.Origin,
					}
					if err != nil {
						entry.Error = err.Error()
						var se *fetch.StatusError
						if errors.As(err, &se) && se.Status != 0 {
							entry.Status = se.Status
						}
					}
					out.AddNetwork(entry)
				}
			})
		})
	}
	out.endLine()
	// Pictures don't wait for the styles, only those that are in them.
	shown := make(chan struct{})
	if opt.AsyncImages {
		var update func()
		if opt.OnUpdate != nil {
			update = func() {
				select {
				case <-shown:
					opt.OnUpdate()
				default: // the first layout takes what is there
				}
			}
		}
		out.startAsyncImages(out.load, imgJobs, update)
	}
	var engine chan struct{} // the scripts' engine starts while the sheets come
	if hasJS && opt.OnLive != nil && opt.AsyncImages && len(files) > 0 {
		engine = make(chan struct{})
		out.spawn(func(context.Context) {
			defer close(engine)
			_ = out.EnsureJS() // runDocumentScripts tries again, and tells
		})
	}
	// The stylesheets come in parallel. Meanwhile the parser of a document that is
	// still coming in looks ahead.
	getSheets := func() {
		runPool(out.load, out.spawn, len(files), len(files), func(ctx context.Context, i int) { out.fetchSheet(ctx, files[i]) })
	}
	if a != nil && len(files) > 0 {
		come := make(chan struct{})
		out.spawn(func(context.Context) {
			defer close(come)
			getSheets()
		})
		out.lookAheadUntil(engine, come)
	} else {
		getSheets()
	}
	wg.Wait()
	if engine != nil {
		<-engine
	}

	if err := ctx.Err(); err != nil {
		_ = out.Close()
		return nil, err
	}
	out.cssReferrers = map[string]cssReferrer{}
	for _, it := range sheetItems {
		if it.file != nil {
			out.useSheet(it.node, it.file)
		} else { // also without text: a script may give it some
			if out.Base != nil {
				clearInlineStylesheetReferrers(it.inline, out.Base, out.cssReferrers)
			}
			out.setSheet(it.node, it.inline)
		}
	}
	if !opt.AsyncImages {
		for _, j := range imgJobs {
			out.imageDone(j)
			if j.warn != "" && !j.preload {
				out.Warnings = append(out.Warnings, j.warn)
			} else if j.img != nil {
				for _, node := range j.nodes {
					replaced[node] = j.img
				}
			}
		}
	}

	if hasJS {
		out.holdRest()
	}
	out.RefreshStyles()
	if opt.AsyncImages {
		// Images download while scripts run and after the page is shown.
		close(shown)
		out.startAsyncImages(out.load, out.backgroundImageJobs(), opt.OnUpdate)
		out.pictured = true
	} else {
		out.fetchImagesSync(ctx, out.backgroundImageJobs())
	}

	// Frames need the engine too, also those of a page that may have no scripts,
	// which then runs none (p.noJS).
	needsJS := hasJS || len(staticIframes) > 0 || a != nil && a.in.hold != nil && !opt.NoJS || // the tools may want it before the rest comes
		(!opt.NoJS && (fetch.WantsScripts(ctx) || namesRules(opt.Header, opt.IframeDepth) || autofocuses(doc) || autoplays(doc) || out.inspected.awaited()))
	if a != nil && !needsJS {
		out.onLive = opt.OnLive
		var ok bool
		if needsJS, ok = out.arriveQuietly(opt.NoJS); !ok {
			return out, ctx.Err()
		}
		if !needsJS {
			out.take(out.arrived)
		}
	}
	if needsJS {
		if err := out.runDocumentScripts(ctx, opt.OnLive, opt.Settle, staticIframes); err != nil {
			out.take(func() { out.Warnings = append(out.Warnings, fmt.Sprintf("js: %v", err)) })
		}
		out.take(func() { out.afterScripts(ctx, opt.AsyncImages) })
	} else {
		out.logLoad("parsed")
		out.take(func() {
			out.newFrames = true
			out.framesBegin() // empty ones, or it would have a runtime
		})
		out.logLoad("DOMContentLoaded")
		out.formsCome()
		out.logLoad("load")
		out.take(func() {
			out.loaded, out.loadEnded = true, true // a runtime may come yet: from the console
			out.lookForIcon()
		})
	}
	out.take(func() {
		if out.svgsDirty {
			out.syncInlineSVGs()
		}
		out.shown = true
	})
	return out, nil
}

// afterScripts sees to what the scripts of the document have made of it.
func (out *Page) afterScripts(ctx context.Context, asyncImages bool) {
	if title, ok := out.Doc.Title(); ok {
		if out.Title = title; out.win != nil {
			out.win.titled(out)
		}
	}
	// Fetch any CSS background/mask images activated by JS class toggles or
	// dynamically injected stylesheets.
	if !asyncImages && ctx.Err() == nil {
		if out.stylesDirty || out.sheets.dirty || out.sheets.quirky != quirky(out.Doc) {
			out.RefreshStyles()
		}
		if more := out.unfetchedBackgroundImageJobs(); len(more) > 0 {
			out.fetchImagesSync(ctx, more)
		}
	}
}

// Resolve makes ref absolute against the page's base URL. An http(s) page
// may not reach file: URLs.
func (p *Page) Resolve(ref string) (string, error) {
	u, err := url.Parse(encodeQuery(p.charset, strings.TrimSpace(ref)))
	if err != nil {
		return "", err
	}
	abs := fetch.Resolve(p.Base, u)
	if abs.Scheme == "file" && p.origin != "" {
		return "", fmt.Errorf("blocked file URL from %s", p.origin)
	}
	return abs.String(), nil
}

func canvasPixels(n *dom.Node) (int, int) {
	w, h := 300, 150
	if v, err := strconv.Atoi(strings.TrimSpace(n.Get("width"))); err == nil && v > 0 {
		w = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(n.Get("height"))); err == nil && v > 0 {
		h = v
	}
	return w, h
}

func readRef(ctx context.Context, base *url.URL, ref string, f *fetch.Fetcher) ([]byte, error) {
	if strings.HasPrefix(ref, "data:") {
		return decodeData(ref)
	}
	u, err := url.Parse(ref)
	if err != nil {
		return nil, err
	}
	abs := fetch.Resolve(base, u)
	if abs.Scheme == "file" && (base.Scheme == "http" || base.Scheme == "https") {
		return nil, fmt.Errorf("blocked file URL from %s", base.Scheme)
	}
	// base is the document or style sheet the reference came from: the
	// referrer, as in Chromium.
	res, err := f.GetFrom(ctx, abs.String(), base.String())
	if err != nil {
		if res != nil && len(res.Body) > 0 {
			return nil, err
		}
		return nil, err
	}
	return res.Body, nil
}

// fetchSubresource fetches a page subresource (script, stylesheet, image) with
// Chromium-matching Sec-Fetch-*, Accept, Origin (for CORS), and document
// Referrer-Policy Referer headers.
func (p *Page) fetchSubresource(ctx context.Context, ref, dest string, from fetchFrom, accept string) ([]byte, error) {
	return p.fetchSubresourceWithReferrer(ctx, ref, dest, from, accept, "")
}

type subresourceMeta struct {
	URL            string
	Readable       bool // scripts may read it: it's the page's own, or CORS lets them
	Status         int
	Request        string // see NetworkEntry
	Referer        string
	Origin         string
	ReferrerPolicy string
	Mismatch       bool // it isn't what the attribute integrity says
}

func (p *Page) fetchSubresourceWithReferrer(ctx context.Context, ref, dest string, from fetchFrom, accept string, referrerOverride string) ([]byte, error) {
	b, _, err := p.fetchSubresourceWithMeta(ctx, ref, dest, from, accept, referrerOverride, "", false)
	return b, err
}

// fetchSubresourceWithMeta runs on any goroutine: see fetchFrom.
func (p *Page) fetchSubresourceWithMeta(ctx context.Context, ref, dest string, from fetchFrom, accept string, referrerOverride, referrerPolicyOverride string, forceCORS bool) ([]byte, subresourceMeta, error) {
	var came *fetch.Response
	failed := error(errNotAsked)
	if from.answered != nil {
		defer func() { from.answered(came, failed) }()
	}
	if strings.HasPrefix(ref, "data:") {
		if err := p.subresourceAllowed(from, dest, &url.URL{Scheme: "data"}, nil); err != nil {
			return nil, subresourceMeta{}, err
		}
		if dest == "script" && from.module {
			if err := moduleType(from.kind, dataType(ref)); err != nil {
				p.AddConsole("error", err.Error())
				return nil, subresourceMeta{}, err
			}
		}
		b, err := decodeData(ref)
		return b, subresourceMeta{}, err
	}
	base := from.doc.base
	if p == nil || p.fetcher == nil || base == nil {
		return nil, subresourceMeta{}, fmt.Errorf("subresource: missing page fetcher or base URL")
	}
	u, err := url.Parse(encodeQuery(from.doc.charset, strings.TrimSpace(ref)))
	if err != nil {
		return nil, subresourceMeta{}, err
	}
	abs := fetch.Resolve(base, u)
	if from.csp.Upgrades() {
		abs = fetch.Upgraded(abs)
	}
	meta := subresourceMeta{URL: abs.String()}
	if abs.Scheme == "file" && p.origin != "" {
		return nil, meta, fmt.Errorf("blocked file URL from %s", p.origin)
	}
	asked := ""
	if dest == "image" { // as in Chromium, before its policy has its say
		abs, _ = p.securedAs(abs, dest, func(error) string { asked = fetch.NewID(); return asked })
	}
	mode, credentials := from.subresourceCORS()
	rule, against, id := "csp", p.subresourceAllowed(from, dest, abs, nil), ""
	if against == nil {
		rule = "mixed-content"
		if abs, against = p.securedAs(abs, dest, func(err error) string {
			if id = fetch.NewID(); err != nil && from.parsed && (from.tag == "script" || from.tag == "link") && referrerOverride == "" { // the preload scanner has asked too
				p.mixedIssue(p.securePage(), abs, dest, mixedBlocked, fetch.NewID())
			}
			return id
		}); against == nil {
			meta.URL = abs.String()
		}
	}
	if against != nil && !fetch.Watching(ctx) {
		return nil, meta, against
	}
	if at := from.doc.url; against == nil && abs.User != nil && (at == nil || at.User == nil || *at.User != *abs.User || fetch.Origin(at) != fetch.Origin(abs)) {
		p.addIssue(Issue{Deprecated: "RequestedSubresourceWithEmbeddedCredentials", In: p, URL: p.Address()})
	}
	if forceCORS && mode != "cors" {
		mode, credentials = "cors", "same-origin"
	}
	hdr := make(http.Header)
	if accept != "" {
		hdr.Set("Accept", accept)
	}
	policy := from.policy
	used := policy
	var refHdr string
	if referrerOverride != "" {
		// External stylesheet url(...) uses the stylesheet's own Referrer-Policy
		// (defaulting to strict-origin-when-cross-origin), not the document's
		// <meta name="referrer">.
		if ru, rerr := url.Parse(referrerOverride); rerr == nil && ru.Scheme != "" {
			refHdr = fetch.ReferrerForPolicy(referrerPolicyOverride, ru, abs)
			used = referrerPolicyOverride
		} else {
			refHdr = fetch.ReferrerForPolicy(policy, from.doc.url, abs)
		}
	} else {
		refHdr = fetch.ReferrerForPolicy(policy, from.doc.url, abs)
	}
	meta.Referer = refHdr
	if refHdr != "" {
		hdr.Set("Referer", refHdr)
	}
	if mode == "cors" && p.origin != "" { // also to its own (FetchParameters::SetCrossOriginAccessControl)
		hdr.Set("Origin", p.origin)
		meta.Origin = p.origin
	}
	if against != nil {
		hdr.Del("Accept")
		if from.refusedBy != nil {
			from.by = from.refusedBy
		}
		if from.priority == "script_late" || from.priority == "image_early" { // so are they ahead of the parser
			from.priority = ""
		}
		r := fetch.Request{ID: cmp.Or(id, asked), Method: http.MethodGet, URL: abs.String(), Header: hdr, Mode: mode, Dest: dest, Policy: used, Priority: from.priority, By: askedBy(from.by, dest, referrerOverride)}
		r.Named = func(id string) { meta.Request = id }
		p.fetcher.TellRefused(p.withTop(ctx), r, rule)
		if dest == "style" && from.sheetAt.file != "" {
			p.addIssue(Issue{Sheet: against, In: p, By: from.sheetAt, URL: meta.URL, Request: meta.Request, SheetRule: from.sheetRule})
		}
		return nil, meta, against
	}
	named := p.preloadUse.ask(wantedFile{abs.String(), dest, mode, credentials}, from.preload)
	begun, steps := time.Now(), &steps{}
	ctx = steps.watch(from.turn.wait(ctx))
	defer from.turn.end()
	res, err := p.do(ctx, fetch.Request{
		Named:           named,
		ID:              cmp.Or(id, asked),
		Method:          http.MethodGet,
		URL:             abs.String(),
		Header:          hdr,
		Credentials:     credentials,
		InitiatorOrigin: p.initiator(),
		Mode:            mode,
		Dest:            dest,
		Policy:          used,
		Priority:        from.priority,
		Begun:           from.begun,
		By:              askedBy(from.by, dest, referrerOverride),
		Allow:           func(to *url.URL) error { return p.subresourceAllowed(from, dest, to, abs) },
	})
	came, failed = res, err
	steps.blocking = from.blocking
	p.timed(meta.URL, initiatorOf(from.tag, dest, referrerOverride != ""), begun, res, steps)
	if res != nil {
		meta.Request = res.Request
		if res.StatusCode != 0 {
			meta.Status = res.StatusCode
		}
		if final, err := url.Parse(res.URL); err == nil {
			meta.Readable = res.Type == "basic" || res.Type == "cors" || res.Type == "" && p.sameOrigin(final)
		}
		if res.Header != nil {
			meta.ReferrerPolicy = fetch.ParseReferrerPolicy(res.Header.Get("Referrer-Policy"))
		}
	}
	if err != nil {
		if errors.Is(err, fetch.ErrCORS) {
			p.refused(err, dest, meta.URL)
		}
		if dest == "script" && !from.module && res != nil && res.Header != nil && statusOf(err) != 0 && !runnable(res.Header) {
			err = refuseScript(res, err)
		}
		if dest == "style" && from.sheetAt.file != "" && ctx.Err() == nil {
			i := Issue{Sheet: err, In: p, By: from.sheetAt, URL: meta.URL}
			if i.SheetRule = from.sheetRule; i.Request == "" {
				if i.Request = fetch.RequestOf(err); res != nil {
					i.Request = res.Request
				}
			}
			p.addIssue(i)
		}
		return nil, meta, err
	}
	if meta.Status == 0 {
		meta.Status = http.StatusOK
	}
	if dest == "script" && from.module && res.Header != nil {
		if err := moduleType(from.kind, fetch.ContentType(res.Header)); err != nil {
			p.noteEntry(ConsoleEntry{Source: FromJavaScript, Level: "error", Text: err.Error(), URL: res.URL, Request: res.Request})
			return nil, meta, err
		}
	} else if dest == "script" && res.Header != nil && abs.Scheme != "blob" && !runnable(res.Header) {
		return nil, meta, refuseScript(res, fmt.Errorf("script %s: refused, its type is %q", abs, fetch.ContentType(res.Header)))
	}
	if dest == "style" && res.Header != nil && (abs.Scheme == "http" || abs.Scheme == "https") {
		final, uerr := url.Parse(res.URL)
		ok, refused := usableStyle(res.Header, from.doc.quirks, uerr == nil && p.sameOrigin(final))
		if refused {
			return nil, meta, fmt.Errorf("style sheet %s: refused, its type is %q", abs, fetch.ContentType(res.Header))
		}
		if !ok {
			res.Body = nil // it counts as an empty one
		}
	}
	if from.integrity != "" {
		if !meta.Readable && (abs.Scheme == "http" || abs.Scheme == "https") && fetch.HasSRI(from.integrity) {
			p.AddNote(FromSecurity, "error", "Subresource Integrity: The resource '"+meta.URL+"' has an integrity attribute, but the resource requires the request to be CORS enabled to check the integrity, and it is not. The resource has been blocked because the integrity cannot be enforced.")
			return nil, meta, errors.New("the integrity of " + meta.URL + " can't be checked")
		}
		if sriErr := fetch.VerifySRI(from.integrity, res.Body); sriErr != nil {
			meta.Mismatch = true
			return nil, meta, sriErr
		}
	}
	if (dest == "script" || dest == "style") && !from.module {
		return textOf(dest, fetch.ContentType(res.Header), res.Body, from.charset, from.doc.charset), meta, nil
	}
	return res.Body, meta, nil
}

func decodeData(s string) ([]byte, error) {
	rest := strings.TrimPrefix(s, "data:")
	comma := strings.Index(rest, ",")
	if comma < 0 {
		return nil, fmt.Errorf("bad data url")
	}
	meta, data := rest[:comma], rest[comma+1:]
	body := unpercent(data)
	if strings.Contains(strings.ToLower(meta), ";base64") {
		text := strings.Join(strings.Fields(string(body)), "")
		return base64.RawStdEncoding.DecodeString(strings.TrimRight(text, "="))
	}
	return body, nil
}

// unpercent decodes %41 and the like. A % that begins no such code stays.
func unpercent(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				out = append(out, byte(v))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return out
}

func hasWord(s, word string) bool {
	for _, p := range strings.Fields(s) {
		if strings.EqualFold(p, word) {
			return true
		}
	}
	return false
}

// isNonScreenMedia reports whether a stylesheet's media attribute exclusively
// targets non-screen media (e.g. "print", "speech", "aural") so Gomium can skip
// downloading and parsing it.
func isNonScreenMedia(media string) bool {
	media = strings.TrimSpace(media)
	if media == "" {
		return false
	}
	sawAny := false
	for _, part := range strings.Split(media, ",") {
		q := strings.ToLower(strings.TrimSpace(part))
		if q == "" {
			continue
		}
		sawAny = true
		fields := strings.Fields(q)
		if len(fields) == 0 {
			return false
		}
		idx := 0
		if fields[0] == "only" {
			idx = 1
		}
		if idx >= len(fields) {
			return false
		}
		switch fields[idx] {
		case "print", "speech", "aural", "braille", "embossed", "tty":
			// Non-screen media query; keep checking remaining comma-separated queries.
		default:
			// Matches screen/all, a media feature like (min-width: ...), or "not ...".
			return false
		}
	}
	return sawAny
}

// NormalizeURL accepts an absolute URL or a filesystem path.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty url")
	}
	switch fetch.SchemeOf(raw) {
	case "":
	case "data":
		return fetch.DataAddress(raw), nil
	case "http", "https":
		if u, err := url.Parse(raw); err == nil && strings.Contains(u.EscapedPath(), "/.") {
			return fetch.Resolve(u, u).String(), nil
		}
		return raw, nil
	default:
		return withoutDots(raw), nil
	}
	if strings.Contains(raw, "://") {
		return raw, nil
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(abs); err == nil && !st.IsDir() {
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
		return u.String(), nil
	}
	if !strings.ContainsAny(raw, "/\\") && strings.Contains(raw, ".") {
		return "https://" + raw, nil
	}
	return "", fmt.Errorf("not a url or file: %s", raw)
}

// emptyPage reports whether address is that of the empty page, which may have a query and
// a fragment.
func emptyPage(address string) bool {
	rest, ok := strings.CutPrefix(address, "about:blank")
	return ok && (rest == "" || rest[0] == '?' || rest[0] == '#')
}

// withoutDots is an address without the steps . and .. in its path, as Chromium has all.
func withoutDots(raw string) string {
	path, _, _ := strings.Cut(raw, "?")
	path, _, _ = strings.Cut(path, "#")
	if !strings.Contains(path, "/.") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "file" {
		return raw
	}
	return new(url.URL).ResolveReference(u).String()
}
