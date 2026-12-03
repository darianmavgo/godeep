package micro

import (
	"flag"
	"fmt"
	log "github.com/micro-editor/micro/v2/internal/mlog"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/pprof"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/go-errors/errors"
	"github.com/micro-editor/micro/v2/internal/action"
	"github.com/micro-editor/micro/v2/internal/buffer"
	"github.com/micro-editor/micro/v2/internal/clipboard"
	"github.com/micro-editor/micro/v2/internal/config"
	"github.com/micro-editor/micro/v2/internal/screen"
	"github.com/micro-editor/micro/v2/internal/shell"
	"github.com/micro-editor/micro/v2/internal/util"
	"github.com/micro-editor/tcell/v2"
	lua "github.com/yuin/gopher-lua"
)

// multiStringFlag is a flag.Value that accumulates multiple values.
type multiStringFlag []string

func (f *multiStringFlag) String() string { return "" }
func (f *multiStringFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

var (
	// Command line flags (godeep: a new flag set each run)
	flags         *flag.FlagSet
	flagVersion   *bool
	flagConfigDir *string
	flagOptions   *bool
	flagDebug     *bool
	flagProfile   *bool
	flagPlugin    *string
	flagClean     *bool
	flagExec      multiStringFlag
	optionFlags   map[string]*string

	sighup chan os.Signal

	timerChan chan func()
)

func InitFlags(args []string) {
	flags = flag.NewFlagSet("micro", flag.ContinueOnError)
	flags.SetOutput(stdout)
	flagVersion = flags.Bool("version", false, "Show the version number and information")
	flagConfigDir = flags.String("config-dir", "", "Specify a custom location for the configuration directory")
	flagOptions = flags.Bool("options", false, "Show all option help")
	flagDebug = flags.Bool("debug", false, "Enable debug mode (prints debug info to ./log.txt)")
	flagProfile = flags.Bool("profile", false, "Enable CPU profiling (writes profile info to ./micro.prof)")
	flagPlugin = flags.String("plugin", "", "Plugin command")
	flagClean = flags.Bool("clean", false, "Clean configuration directory")
	flagExec = nil
	// Note: keep this in sync with the man page in assets/packaging/micro.1
	flags.Usage = func() {
		fmt.Fprintln(stdout, "Usage: micro [OPTION]... [FILE]... [+LINE[:COL]] [+/REGEX]")
		fmt.Fprintln(stdout, "       micro [OPTION]... [FILE[:LINE[:COL]]]...  (only if the `parsecursor` option is enabled)")
		fmt.Fprintln(stdout, "-clean")
		fmt.Fprintln(stdout, "    \tClean the configuration directory and exit")
		fmt.Fprintln(stdout, "-config-dir dir")
		fmt.Fprintln(stdout, "    \tSpecify a custom location for the configuration directory")
		fmt.Fprintln(stdout, "FILE:LINE[:COL] (only if the `parsecursor` option is enabled)")
		fmt.Fprintln(stdout, "FILE +LINE[:COL]")
		fmt.Fprintln(stdout, "    \tSpecify a line and column to start the cursor at when opening a buffer")
		fmt.Fprintln(stdout, "+/REGEX")
		fmt.Fprintln(stdout, "    \tSpecify a regex to search for when opening a buffer")
		fmt.Fprintln(stdout, "-options")
		fmt.Fprintln(stdout, "    \tShow all options help and exit")
		fmt.Fprintln(stdout, "-debug")
		fmt.Fprintln(stdout, "    \tEnable debug mode (enables logging to ./log.txt)")
		fmt.Fprintln(stdout, "-profile")
		fmt.Fprintln(stdout, "    \tEnable CPU profiling (writes profile info to ./micro.prof")
		fmt.Fprintln(stdout, "    \tso it can be analyzed later with \"go tool pprof micro.prof\")")
		fmt.Fprintln(stdout, "-version")
		fmt.Fprintln(stdout, "    \tShow the version number and information and exit")
		fmt.Fprintln(stdout, "-exec command")
		fmt.Fprintln(stdout, "    \tRun a command after the editor initializes (may be repeated)")

		fmt.Fprint(stdout, "\nMicro's plugins can be managed at the command line with the following commands.\n")
		fmt.Fprintln(stdout, "-plugin install [PLUGIN]...")
		fmt.Fprintln(stdout, "    \tInstall plugin(s)")
		fmt.Fprintln(stdout, "-plugin remove [PLUGIN]...")
		fmt.Fprintln(stdout, "    \tRemove plugin(s)")
		fmt.Fprintln(stdout, "-plugin update [PLUGIN]...")
		fmt.Fprintln(stdout, "    \tUpdate plugin(s) (if no argument is given, updates all plugins)")
		fmt.Fprintln(stdout, "-plugin search [PLUGIN]...")
		fmt.Fprintln(stdout, "    \tSearch for a plugin")
		fmt.Fprintln(stdout, "-plugin list")
		fmt.Fprintln(stdout, "    \tList installed plugins")
		fmt.Fprintln(stdout, "-plugin available")
		fmt.Fprintln(stdout, "    \tList available plugins")

		fmt.Fprint(stdout, "\nMicro's options can also be set via command line arguments for quick\nadjustments. For real configuration, please use the settings.json\nfile (see 'help options').\n\n")
		fmt.Fprintln(stdout, "-<option> value")
		fmt.Fprintln(stdout, "    \tSet `option` to `value` for this session")
		fmt.Fprintln(stdout, "    \tFor example: `micro -syntax off file.c`")
		fmt.Fprintln(stdout, "\nUse `micro -options` to see the full list of configuration options")
	}

	optionFlags = make(map[string]*string)

	for k, v := range config.DefaultAllSettings() {
		optionFlags[k] = flags.String(k, "", fmt.Sprintf("The %s option. Default value: '%v'.", k, v))
	}
	flags.Var(&flagExec, "exec", "Run a command after the editor initializes (may be repeated)")

	if err := flags.Parse(args); err != nil {
		exit(2)
	}

	if *flagVersion {
		// If -version was passed
		fmt.Fprintln(stdout, "Version:", util.Version)
		fmt.Fprintln(stdout, "Commit hash:", util.CommitHash)
		fmt.Fprintln(stdout, "Compiled on", util.CompileDate)
		exit(0)
	}

	if *flagOptions {
		// If -options was passed
		var keys []string
		m := config.DefaultAllSettings()
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := m[k]
			fmt.Fprintf(stdout, "-%s value\n", k)
			fmt.Fprintf(stdout, "    \tDefault value: '%v'\n", v)
		}
		exit(0)
	}

	if util.Debug == "OFF" && *flagDebug {
		util.Debug = "ON"
	}
}

// DoPluginFlags parses and executes any flags that require LoadAllPlugins (-plugin and -clean)
func DoPluginFlags() {
	if *flagClean || *flagPlugin != "" {
		config.LoadAllPlugins()

		if *flagPlugin != "" {
			args := flags.Args()

			config.PluginCommand(stdout, *flagPlugin, args)
		} else if *flagClean {
			CleanConfig()
		}

		exit(0)
	}
}

// LoadInput determines which files should be loaded into buffers
// based on the input stored in flags.Args()
func LoadInput(args []string) []*buffer.Buffer {
	// There are a number of ways micro should start given its input

	// 1. If it is given a files in flags.Args(), it should open those

	// 2. If there is no input file and the input is not a terminal, that means
	// something is being piped in and the stdin should be opened in an
	// empty buffer

	// 3. If there is no input file and the input is a terminal, an empty buffer
	// should be opened

	buffers := make([]*buffer.Buffer, 0, len(args))

	files := make([]string, 0, len(args))

	flagStartPos := buffer.Loc{-1, -1}
	posFlagr := regexp.MustCompile(`^\+(\d+)(?::(\d+))?$`)
	posIndex := -1

	searchText := ""
	searchFlagr := regexp.MustCompile(`^\+\/(.+)$`)
	searchIndex := -1

	for i, a := range args {
		posMatch := posFlagr.FindStringSubmatch(a)
		if len(posMatch) == 3 && posMatch[2] != "" {
			line, err := strconv.Atoi(posMatch[1])
			if err != nil {
				screen.TermMessage(err)
				continue
			}
			col, err := strconv.Atoi(posMatch[2])
			if err != nil {
				screen.TermMessage(err)
				continue
			}
			flagStartPos = buffer.Loc{col - 1, line - 1}
			posIndex = i
		} else if len(posMatch) == 3 && posMatch[2] == "" {
			line, err := strconv.Atoi(posMatch[1])
			if err != nil {
				screen.TermMessage(err)
				continue
			}
			flagStartPos = buffer.Loc{0, line - 1}
			posIndex = i
		} else {
			searchMatch := searchFlagr.FindStringSubmatch(a)
			if len(searchMatch) == 2 {
				searchText = searchMatch[1]
				searchIndex = i
			} else {
				files = append(files, a)
			}
		}
	}

	command := buffer.Command{
		StartCursor:      flagStartPos,
		SearchRegex:      searchText,
		SearchAfterStart: searchIndex > posIndex,
	}

	if len(files) > 0 {
		// Option 1
		// We go through each file and load it
		for i := 0; i < len(files); i++ {
			buf, err := buffer.NewBufferFromFileWithCommand(files[i], buffer.BTDefault, command)
			if err != nil {
				screen.TermMessage(err)
				continue
			}
			// If the file didn't exist, input will be empty, and we'll open an empty buffer
			buffers = append(buffers, buf)
		}
	} else {
		btype := buffer.BTDefault
		if false { // godeep: micro always has the terminal
			// Option 2
			// The input is not a terminal, so something is being piped in
			// and we should read from stdin
			input, err := io.ReadAll(os.Stdin)
			if err != nil {
				screen.TermMessage("Error reading from stdin: ", err)
				input = []byte{}
			}
			buffers = append(buffers, buffer.NewBufferFromStringWithCommand(string(input), "", btype, command))
		} else {
			// Option 3, just open an empty buffer
			buffers = append(buffers, buffer.NewBufferFromStringWithCommand("", "", btype, command))
		}
	}

	return buffers
}

func checkBackup(name string) error {
	target := filepath.Join(config.ConfigDir, name)
	backup := target + util.BackupSuffix
	if info, err := os.Stat(backup); err == nil {
		input, err := os.ReadFile(backup)
		if err == nil {
			t := info.ModTime()
			msg := fmt.Sprintf(buffer.BackupMsg, target, t.Format("Mon Jan _2 at 15:04, 2006"), backup)
			choice := screen.TermPrompt(msg, []string{"r", "i", "a", "recover", "ignore", "abort"}, true)

			if choice%3 == 0 {
				// recover
				err := os.WriteFile(target, input, util.FileMode)
				if err != nil {
					return err
				}
				return os.Remove(backup)
			} else if choice%3 == 1 {
				// delete
				return os.Remove(backup)
			} else if choice%3 == 2 {
				// abort
				return errors.New("Aborted")
			}
		}
	}
	return nil
}

// exit ends this run of micro (godeep: its goroutine, not the machine).
func exit(rc int) {
	cleanup()
	runtime.Goexit()
}

var cleanupOnce *sync.Once

func cleanup() { cleanupOnce.Do(finish) }

func finish() {
	close(stopped)
	err := config.RunPluginFn("deinit")
	if err != nil {
		screen.TermMessage(err)
	}

	for _, b := range buffer.OpenBuffers {
		if !b.Modified() {
			b.Fini()
		}
	}

	if screen.Screen != nil {
		screen.Screen.Fini()
	}
}

func main(args []string) {
	defer func() {
		cleanup()
		if util.Stdout.Len() > 0 {
			fmt.Fprint(stdout, util.Stdout.String())
			util.Stdout.Reset()
		}
	}()

	var err error

	InitFlags(args)

	if *flagProfile {
		f, err := os.Create("micro.prof")
		if err != nil {
			log.Fatal("error creating CPU profile: ", err)
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			log.Fatal("error starting CPU profile: ", err)
		}
		defer pprof.StopCPUProfile()
	}

	InitLog()

	err = config.InitConfigDir(*flagConfigDir)
	if err != nil {
		screen.TermMessage(err)
	}

	config.InitRuntimeFiles(true)
	config.InitPlugins()

	err = checkBackup("settings.json")
	if err != nil {
		screen.TermMessage(err)
		exit(1)
	}

	err = config.ReadSettings()
	if err != nil {
		screen.TermMessage(err)
	}
	err = config.InitGlobalSettings()
	if err != nil {
		screen.TermMessage(err)
	}

	// flag options
	for k, v := range optionFlags {
		if *v != "" {
			nativeValue, err := config.GetNativeValue(k, *v)
			if err != nil {
				screen.TermMessage(err)
				continue
			}
			if err = config.OptionIsValid(k, nativeValue); err != nil {
				screen.TermMessage(err)
				continue
			}
			config.GlobalSettings[k] = nativeValue
			config.VolatileSettings[k] = true
		}
	}

	DoPluginFlags()

	err = screen.Init()
	if err != nil {
		fmt.Fprintln(stdout, err)
		fmt.Fprintln(stdout, "Fatal: Micro could not initialize a Screen.")
		exit(1)
	}

	// godeep: no OS signals; Run sends on util.Sigterm when its context ends

	m := clipboard.SetMethod(config.GetGlobalOption("clipboard").(string))
	clipErr := clipboard.Initialize(m)

	defer func() {
		if err := recover(); err != nil {
			if e, ok := err.(*lua.ApiError); ok {
				fmt.Fprintln(stdout, "Lua API error:", e)
			} else {
				fmt.Fprintln(stdout, "Micro encountered an error:", errors.Wrap(err, 2).ErrorStack(), "\nIf you can reproduce this error, please report it at https://github.com/micro-editor/micro/issues")
			}
			// immediately backup all buffers with unsaved changes
			for _, b := range buffer.OpenBuffers {
				if b.Modified() {
					b.Backup()
				}
			}
			exit(1)
		}
	}()

	err = config.LoadAllPlugins()
	if err != nil {
		screen.TermMessage(err)
	}

	err = checkBackup("bindings.json")
	if err != nil {
		screen.TermMessage(err)
		exit(1)
	}

	action.InitBindings()
	action.InitCommands()

	timerChan = make(chan func())

	err = config.RunPluginFn("preinit")
	if err != nil {
		screen.TermMessage(err)
	}

	action.InitGlobals()
	buffer.SetMessager(action.InfoBar)
	args = flags.Args()
	b := LoadInput(args)

	if len(b) == 0 {
		// No buffers to open
		screen.Screen.Fini()
		runtime.Goexit()
	}

	action.InitTabs(b)

	err = config.RunPluginFn("init")
	if err != nil {
		screen.TermMessage(err)
	}

	err = config.RunPluginFn("postinit")
	if err != nil {
		screen.TermMessage(err)
	}

	err = config.InitColorscheme()
	if err != nil {
		screen.TermMessage(err)
	}

	if clipErr != nil {
		log.Println(clipErr, " or change 'clipboard' option")
	}

	config.StartAutoSave()
	if a := config.GetGlobalOption("autosave").(float64); a > 0 {
		config.SetAutoTime(a)
	}

	screen.Events = make(chan tcell.Event)

	// Here is the event loop which runs in a separate thread
	go func() {
		for {
			screen.Lock()
			var e tcell.Event
			if screen.Screen != nil {
				e = screen.Screen.PollEvent()
			}
			screen.Unlock()
			if e == nil {
				// godeep: the screen is finished: micro quit (this
				// goroutine ends) or is between TempFini and TempStart
				select {
				case <-stopped:
					return
				case <-time.After(20 * time.Millisecond):
				}
				continue
			}
			select {
			case screen.Events <- e:
			case <-stopped:
				return
			}
		}
	}()

	// clear the drawchan so we don't redraw excessively
	// if someone requested a redraw before we started displaying
	for len(screen.DrawChan()) > 0 {
		<-screen.DrawChan()
	}

	// wait for initial resize event
	select {
	case event := <-screen.Events:
		action.Tabs.HandleEvent(event)
	case <-time.After(10 * time.Millisecond):
		// time out after 10ms
	}

	for _, cmd := range flagExec {
		action.MainTab().CurPane().HandleCommand(cmd)
	}

	for {
		DoEvent()
	}
}

// DoEvent runs the main action loop of the editor
func DoEvent() {
	var event tcell.Event

	// Display everything
	screen.Screen.Fill(' ', config.DefStyle)
	screen.Screen.HideCursor()
	action.Tabs.Display()
	for _, ep := range action.MainTab().Panes {
		ep.Display()
	}
	action.MainTab().Display()
	action.InfoBar.Display()
	screen.Screen.Show()

	// Check for new events
	select {
	case f := <-shell.Jobs:
		// If a new job has finished while running in the background we should execute the callback
		f.Function(f.Output, f.Args)
	case <-config.Autosave:
		for _, b := range buffer.OpenBuffers {
			b.AutoSave()
		}
	case event = <-screen.Events:
	case <-screen.DrawChan():
		for len(screen.DrawChan()) > 0 {
			<-screen.DrawChan()
		}
	case f := <-timerChan:
		f()
	case <-sighup:
		exit(0)
	case <-util.Sigterm:
		exit(0)
	}

	if e, ok := event.(*tcell.EventError); ok {
		log.Println("tcell event error: ", e.Error())

		if e.Err() == io.EOF {
			// shutdown due to terminal closing/becoming inaccessible
			exit(0)
		}
		return
	}

	if event != nil {
		_, resize := event.(*tcell.EventResize)
		if resize {
			action.InfoBar.HandleEvent(event)
			action.Tabs.HandleEvent(event)
		} else if action.InfoBar.HasPrompt {
			action.InfoBar.HandleEvent(event)
		} else {
			action.Tabs.HandleEvent(event)
		}
	}

	err := config.RunPluginFn("onAnyEvent")
	if err != nil {
		screen.TermMessage(err)
	}
}
