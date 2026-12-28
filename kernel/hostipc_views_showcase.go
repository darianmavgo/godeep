package kernel

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/darianmavgo/hostui/uiview"
	swiftui "github.com/darianmavgo/hostui/swiftui/template"
)

var showcaseTemplates = sync.OnceValue(func() map[string]uiview.Executer {
	return map[string]uiview.Executer{
		"swiftui": swiftui.Must(swiftui.ParseFS(viewFiles, "views/showcase.swiftui")),
	}
})

type showcaseState struct {
	mu           sync.Mutex
	activeTab    string
	eventCount   int
	lastEvent    string
	showWindow   bool
	showPanel    bool
	showMenuBar  bool
	showCommands bool
	dockBadge    string
	alertSeq     int
	alertID      string
	openSeq      int
	openPanelID  string
	pickedFile   string
	textInput    string
	toggleOn     bool
	sliderValue  float64
	stepperValue float64
	pickerValue  string
	pickedColor  string
}

var demoShowcase = &showcaseState{
	activeTab:    "app",
	sliderValue:  64,
	stepperValue: 3,
	pickerValue:  "cyan",
	pickedColor:  "#3B82F6",
}

type showcaseViewData struct {
	ActiveTab       string
	EventCountLabel string
	LastEvent       string
	ShowWindow      bool
	ShowPanel       bool
	ShowMenuBar     bool
	ShowCommands    bool
	DockBadge       string
	AlertID         string
	OpenPanelID     string
	PickedFile      string
	TextInput       string
	ToggleOn        bool
	SliderValue     float64
	SliderLabel     string
	StepperValue    float64
	StepperLabel    string
	PickerValue     string
	PickedColor     string
}

func (s *hostIPCService) showcaseView() *uiview.View {
	return &uiview.View{
		Name:      "showcase",
		Templates: showcaseTemplates(),
		Data: func(ctx context.Context) (any, error) {
			demoShowcase.mu.Lock()
			defer demoShowcase.mu.Unlock()
			return showcaseViewData{
				ActiveTab:       demoShowcase.activeTab,
				EventCountLabel: fmt.Sprintf("%d IPC events", demoShowcase.eventCount),
				LastEvent:       demoShowcase.lastEvent,
				ShowWindow:      demoShowcase.showWindow,
				ShowPanel:       demoShowcase.showPanel,
				ShowMenuBar:     demoShowcase.showMenuBar,
				ShowCommands:    demoShowcase.showCommands,
				DockBadge:       demoShowcase.dockBadge,
				AlertID:         demoShowcase.alertID,
				OpenPanelID:     demoShowcase.openPanelID,
				PickedFile:      demoShowcase.pickedFile,
				TextInput:       demoShowcase.textInput,
				ToggleOn:        demoShowcase.toggleOn,
				SliderValue:     demoShowcase.sliderValue,
				SliderLabel:     fmt.Sprintf("%.0f%%", demoShowcase.sliderValue),
				StepperValue:    demoShowcase.stepperValue,
				StepperLabel:    fmt.Sprintf("Count: %.0f", demoShowcase.stepperValue),
				PickerValue:     demoShowcase.pickerValue,
				PickedColor:     demoShowcase.pickedColor,
			}, nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			demoShowcase.mu.Lock()
			defer demoShowcase.mu.Unlock()
			demoShowcase.eventCount++
			switch id {
			case "main_tabs":
				demoShowcase.activeTab = value
				demoShowcase.lastEvent = "Switched tab → " + value
			case "toggle_window":
				demoShowcase.showWindow = !demoShowcase.showWindow
				demoShowcase.lastEvent = fmt.Sprintf("Dynamic Window → %v", demoShowcase.showWindow)
			case "dyn_window":
				if event == "close" {
					demoShowcase.showWindow = false
					demoShowcase.lastEvent = "Dynamic Window closed by user"
				}
			case "toggle_panel":
				demoShowcase.showPanel = !demoShowcase.showPanel
				demoShowcase.lastEvent = fmt.Sprintf("HUD Panel → %v", demoShowcase.showPanel)
			case "dyn_panel":
				if event == "close" {
					demoShowcase.showPanel = false
					demoShowcase.lastEvent = "HUD Panel closed by user"
				}
			case "toggle_menubar":
				demoShowcase.showMenuBar = !demoShowcase.showMenuBar
				demoShowcase.lastEvent = fmt.Sprintf("MenuBarExtra → %v", demoShowcase.showMenuBar)
			case "toggle_commands":
				demoShowcase.showCommands = !demoShowcase.showCommands
				demoShowcase.lastEvent = fmt.Sprintf("Dynamic Commands menu → %v", demoShowcase.showCommands)
			case "toggle_badge":
				if demoShowcase.dockBadge == "" {
					demoShowcase.dockBadge = "42"
				} else {
					demoShowcase.dockBadge = ""
				}
				demoShowcase.lastEvent = "DockBadge → " + demoShowcase.dockBadge
			case "trigger_alert":
				demoShowcase.alertSeq++
				demoShowcase.alertID = fmt.Sprintf("alert_%d", demoShowcase.alertSeq)
				demoShowcase.lastEvent = "Triggered native NSAlert #" + strconv.Itoa(demoShowcase.alertSeq)
			case "alert_ok", "alert_cancel":
				demoShowcase.alertID = ""
				demoShowcase.lastEvent = "NSAlert response: " + value
			case "trigger_open":
				demoShowcase.openSeq++
				demoShowcase.openPanelID = fmt.Sprintf("open_%d", demoShowcase.openSeq)
				demoShowcase.lastEvent = "Opened native NSOpenPanel"
			case "text_input":
				demoShowcase.textInput = value
				demoShowcase.lastEvent = "Submitted text: " + value
			case "send_text":
				if t := formField(value, "text_input"); t != "" {
					demoShowcase.textInput = t
				}
				demoShowcase.lastEvent = "Sent text: " + demoShowcase.textInput
			case "toggle_mode":
				demoShowcase.toggleOn = (value == "true")
				demoShowcase.lastEvent = fmt.Sprintf("Toggle → %v", demoShowcase.toggleOn)
			case "slider_val":
				if f, err := strconv.ParseFloat(value, 64); err == nil {
					demoShowcase.sliderValue = f
					demoShowcase.lastEvent = fmt.Sprintf("Slider → %.0f%%", f)
				}
			case "stepper_val":
				if f, err := strconv.ParseFloat(value, 64); err == nil {
					demoShowcase.stepperValue = f
					demoShowcase.lastEvent = fmt.Sprintf("Stepper → %.0f", f)
				}
			case "picker_accent":
				demoShowcase.pickerValue = value
				demoShowcase.lastEvent = "Picker → " + value
			case "color_pick":
				demoShowcase.pickedColor = value
				demoShowcase.lastEvent = "ColorPicker → " + value
			case "menu_reset":
				demoShowcase.showWindow = false
				demoShowcase.showPanel = false
				demoShowcase.showMenuBar = false
				demoShowcase.showCommands = false
				demoShowcase.dockBadge = ""
				demoShowcase.alertID = ""
				demoShowcase.openPanelID = ""
				demoShowcase.pickedFile = ""
				demoShowcase.textInput = ""
				demoShowcase.toggleOn = false
				demoShowcase.sliderValue = 64
				demoShowcase.stepperValue = 3
				demoShowcase.pickerValue = "cyan"
				demoShowcase.pickedColor = "#3B82F6"
				demoShowcase.lastEvent = "Demo state reset"
			default:
				if id == demoShowcase.openPanelID {
					demoShowcase.openPanelID = ""
					if event == "select" {
						demoShowcase.pickedFile = value
						demoShowcase.lastEvent = "Picked file: " + value
					} else {
						demoShowcase.lastEvent = "NSOpenPanel cancelled"
					}
				} else {
					demoShowcase.lastEvent = fmt.Sprintf("IPC input: %s (%s) = %s", id, event, value)
				}
			}
			return demoShowcase.lastEvent, nil
		},
	}
}
