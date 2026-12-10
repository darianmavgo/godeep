import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Material
import QtQuick.Layouts

ApplicationWindow {
    id: win
    width: 1100
    height: 720
    minimumWidth: 720
    minimumHeight: 460
    visible: backend.windowWanted
    title: "GoDeep"
    color: "#0e0e10"

    Material.theme: Material.Dark
    Material.accent: theme.accent
    Material.roundedScale: theme.radius

    property bool helpVisible: false
    readonly property var pages: [
        { id: "hub", label: qsTr("Hub"), keys: "Ctrl+1" },
        { id: "shell", label: qsTr("Shell"), keys: "Ctrl+2" },
        { id: "files", label: qsTr("Files"), keys: "Ctrl+3" },
        { id: "procs", label: qsTr("Processes"), keys: "Ctrl+4" },
        { id: "devices", label: qsTr("Devices"), keys: "Ctrl+5" },
        { id: "logs", label: qsTr("Kernel Log"), keys: "Ctrl+6" },
        { id: "focus", label: qsTr("Focus"), keys: "Ctrl+7" },
        { id: "notes", label: qsTr("Notes"), keys: "Ctrl+8" }
    ]
    // Single-key shortcuts must not fire while something is being typed.
    readonly property bool typing: activeFocusItem !== null && activeFocusItem.hasOwnProperty("cursorPosition")

    Connections {
        target: backend
        function onActivateRequested() {
            win.show()
            win.raise()
            win.requestActivate()
        }
    }

    Shortcut { sequence: "?"; enabled: !win.typing; context: Qt.ApplicationShortcut; onActivated: win.helpVisible = !win.helpVisible }
    Shortcut { sequence: "F1"; context: Qt.ApplicationShortcut; onActivated: win.helpVisible = !win.helpVisible }
    Shortcut { sequence: "Escape"; enabled: win.helpVisible; context: Qt.ApplicationShortcut; onActivated: win.helpVisible = false }
    Shortcut { sequence: "Q"; enabled: !win.typing; context: Qt.ApplicationShortcut; onActivated: Qt.quit() }
    Shortcut { sequences: [StandardKey.Quit]; context: Qt.ApplicationShortcut; onActivated: Qt.quit() }
    Shortcut { sequence: "Ctrl+1"; context: Qt.ApplicationShortcut; onActivated: backend.page = "hub" }
    Shortcut { sequence: "Ctrl+2"; context: Qt.ApplicationShortcut; onActivated: backend.page = "shell" }
    Shortcut { sequence: "Ctrl+3"; context: Qt.ApplicationShortcut; onActivated: backend.page = "files" }
    Shortcut { sequence: "Ctrl+4"; context: Qt.ApplicationShortcut; onActivated: backend.page = "procs" }
    Shortcut { sequence: "Ctrl+5"; context: Qt.ApplicationShortcut; onActivated: backend.page = "devices" }
    Shortcut { sequence: "Ctrl+6"; context: Qt.ApplicationShortcut; onActivated: backend.page = "logs" }
    Shortcut { sequence: "Ctrl+7"; context: Qt.ApplicationShortcut; onActivated: backend.page = "focus" }
    Shortcut { sequence: "Ctrl+8"; context: Qt.ApplicationShortcut; onActivated: backend.page = "notes" }
    Shortcut { sequence: "Ctrl+R"; context: Qt.ApplicationShortcut; enabled: !backend.connected; onActivated: backend.retry() }

    // Right-to-left languages mirror the window; the Translator sets the
    // application's layout direction.
    Item {
        anchors.fill: parent
        LayoutMirroring.enabled: Qt.application.layoutDirection === Qt.RightToLeft
        LayoutMirroring.childrenInherit: true

        RowLayout {
            anchors.fill: parent
            spacing: 0

            // Navigation
            Rectangle {
                Layout.fillHeight: true
                Layout.preferredWidth: 200
                color: "#141417"

                ColumnLayout {
                    anchors.fill: parent
                    anchors.margins: 12
                    spacing: 4

                    RowLayout {
                        Layout.bottomMargin: 12
                        spacing: 10
                        Image {
                            source: "qrc:/godeep.png"
                            sourceSize.width: 28
                            sourceSize.height: 28
                            Layout.preferredWidth: 28
                            Layout.preferredHeight: 28
                        }
                        Label { text: "GoDeep"; font.pixelSize: 20; font.bold: true }
                    }

                    Repeater {
                        model: win.pages
                        delegate: ItemDelegate {
                            required property var modelData
                            Layout.fillWidth: true
                            highlighted: backend.page === modelData.id
                            enabled: backend.connected
                            onClicked: backend.page = modelData.id
                            contentItem: RowLayout {
                                Label { text: modelData.label; Layout.fillWidth: true; elide: Text.ElideRight }
                                Label { text: modelData.keys; opacity: 0.45; font.pixelSize: 11 }
                            }
                            background: Rectangle {
                                radius: Math.min(4, theme.radius)
                                color: parent.highlighted ? Qt.alpha(theme.accent, 0.18) : parent.hovered ? "#1d1d22" : "transparent"
                            }
                        }
                    }

                    Item { Layout.fillHeight: true }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("? shortcuts")
                        opacity: 0.45
                        font.pixelSize: 12
                    }
                }
            }

            ColumnLayout {
                Layout.fillWidth: true
                Layout.fillHeight: true
                spacing: 0

                // Live vitals from telemetry.subscribe.
                Row {
                    Layout.fillWidth: true
                    Layout.leftMargin: 16
                    Layout.rightMargin: 12
                    Layout.topMargin: 8
                    visible: backend.connected && backend.vitals.length > 0
                    spacing: 8
                    Repeater {
                        model: backend.vitals
                        delegate: Rectangle {
                            required property var modelData
                            radius: Math.min(4, theme.radius)
                            color: "#17171b"
                            border.color: "#24242a"
                            width: pill.implicitWidth + 16
                            height: 26
                            Row {
                                id: pill
                                anchors.centerIn: parent
                                spacing: 6
                                Label { text: modelData.label; opacity: 0.55; font.pixelSize: 12 }
                                Label { text: modelData.value; font.pixelSize: 12; color: theme.accent }
                            }
                        }
                    }
                }

                StackLayout {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    visible: backend.connected
                    currentIndex: Math.max(0, ["hub", "shell", "files", "procs", "devices", "logs", "focus", "notes"].indexOf(backend.page))

                    HubPage {}
                    ShellPage { active: backend.page === "shell" }
                    FilesPage {}
                    ProcessPage {}
                    DevicesPage {}
                    KernelLogPage {}
                    FocusPage {}
                    ViewPage { view: "notes" }
                }

                // Not connected: say why, and offer to try again.
                Item {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    visible: !backend.connected

                    ColumnLayout {
                        anchors.centerIn: parent
                        width: Math.min(parent.width - 64, 560)
                        spacing: 16

                        Label {
                            Layout.fillWidth: true
                            text: backend.failure === "" ? backend.status : qsTr("GoDeep isn't running")
                            font.pixelSize: 22
                            wrapMode: Text.Wrap
                        }
                        Label {
                            Layout.fillWidth: true
                            visible: backend.failure !== ""
                            text: backend.failure
                            wrapMode: Text.Wrap
                            opacity: 0.75
                        }
                        BusyIndicator { visible: backend.failure === ""; running: visible }
                        Button {
                            visible: backend.failure !== ""
                            text: qsTr("Retry (Ctrl+R)")
                            highlighted: true
                            onClicked: backend.retry()
                        }
                    }
                }

                // Status line
                Rectangle {
                    Layout.fillWidth: true
                    Layout.preferredHeight: 28
                    color: "#141417"
                    RowLayout {
                        anchors.fill: parent
                        anchors.leftMargin: 12
                        anchors.rightMargin: 12
                        Rectangle {
                            width: 8; height: 8; radius: 4
                            color: backend.connected ? theme.accent : "#6b6b70"
                        }
                        Label {
                            Layout.fillWidth: true
                            text: backend.connected && backend.failure !== "" ? backend.failure : backend.status
                            elide: Text.ElideRight
                            font.pixelSize: 12
                            opacity: 0.7
                        }
                    }
                }
            }
        }

        HelpOverlay {
            anchors.fill: parent
            visible: win.helpVisible
        }
    }
}
