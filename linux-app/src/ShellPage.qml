import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Material
import QtQuick.Layouts

// Interactive godeep shells (tty.open), one tab each.
ColumnLayout {
    id: page
    spacing: 0

    property bool active: false
    property var shells: backend.shells
    property int current: 0
    readonly property var session: shells.length > 0 ? shells[Math.min(current, shells.length - 1)] : null

    onActiveChanged: if (active) input.forceActiveFocus()
    onShellsChanged: if (current >= shells.length) current = Math.max(0, shells.length - 1)

    function newShell() {
        backend.newShell()
        current = shells.length - 1
        input.forceActiveFocus()
    }

    Shortcut { sequence: "Ctrl+T"; enabled: page.active; context: Qt.ApplicationShortcut; onActivated: page.newShell() }
    Shortcut {
        sequence: "Ctrl+W"; enabled: page.active && page.session !== null; context: Qt.ApplicationShortcut
        onActivated: backend.closeShell(page.session)
    }
    Shortcut { sequence: "Ctrl+L"; enabled: page.active && page.session !== null; context: Qt.ApplicationShortcut; onActivated: page.session.clear() }
    Shortcut { sequence: "Ctrl+PgDown"; enabled: page.active; context: Qt.ApplicationShortcut; onActivated: page.current = (page.current + 1) % Math.max(1, page.shells.length) }
    Shortcut { sequence: "Ctrl+PgUp"; enabled: page.active; context: Qt.ApplicationShortcut; onActivated: page.current = (page.current + page.shells.length - 1) % Math.max(1, page.shells.length) }

    // Tabs
    Rectangle {
        Layout.fillWidth: true
        Layout.preferredHeight: 44
        color: "#121215"
        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 8
            anchors.rightMargin: 8
            spacing: 4
            ListView {
                Layout.fillWidth: true
                Layout.fillHeight: true
                orientation: ListView.Horizontal
                spacing: 4
                clip: true
                model: page.shells
                delegate: TabButton {
                    required property var modelData
                    required property int index
                    text: modelData.title
                    checked: index === page.current
                    width: implicitWidth
                    height: 40
                    onClicked: { page.current = index; input.forceActiveFocus() }
                }
            }
            ToolButton { text: qsTr("+ New shell"); onClicked: page.newShell(); ToolTip.text: "Ctrl+T"; ToolTip.visible: hovered }
            ToolButton { text: qsTr("Clear"); enabled: page.session !== null; onClicked: page.session.clear(); ToolTip.text: "Ctrl+L"; ToolTip.visible: hovered }
            ToolButton { text: qsTr("Close"); enabled: page.session !== null; onClicked: backend.closeShell(page.session); ToolTip.text: "Ctrl+W"; ToolTip.visible: hovered }
        }
    }

    // Transcript
    ScrollView {
        id: scroll
        Layout.fillWidth: true
        Layout.fillHeight: true
        clip: true
        ScrollBar.horizontal.policy: ScrollBar.AlwaysOff

        TextArea {
            id: transcript
            readOnly: true
            selectByMouse: true
            wrapMode: TextEdit.WrapAnywhere
            font.family: "monospace"
            font.pixelSize: 14
            text: page.session ? page.session.transcript : ""
            background: Rectangle { color: "#0e0e10" }
            leftPadding: 16
            rightPadding: 16
            topPadding: 12
            // Follow the output as it arrives.
            onTextChanged: cursorPosition = length
            // Selecting text isn't a reason to stop typing commands.
            onActiveFocusChanged: if (activeFocus && selectedText === "") input.forceActiveFocus()
        }
    }

    // Input
    Rectangle {
        Layout.fillWidth: true
        Layout.preferredHeight: 76
        color: "#141417"
        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 16
            anchors.rightMargin: 12
            spacing: 8
            Label { text: "$"; font.family: "monospace"; font.pixelSize: 15; color: theme.accent }
            TextField {
                id: input
                Layout.fillWidth: true
                font.family: "monospace"
                font.pixelSize: 15
                enabled: page.session !== null && !page.session.exited
                placeholderText: page.session && page.session.exited ? qsTr("This shell has exited. Ctrl+T opens a new one.") : qsTr("Type a godeep command, Enter to run, Tab to complete")
                Keys.onReturnPressed: { page.session.sendLine(text); text = "" }
                Keys.onEnterPressed: { page.session.sendLine(text); text = "" }
                Keys.onUpPressed: { const v = page.session.previous(); text = v; cursorPosition = length }
                Keys.onDownPressed: { text = page.session.next(); cursorPosition = length }
                Keys.onTabPressed: page.session.complete(text)
                Keys.onPressed: (event) => {
                    // Ctrl+C with nothing selected interrupts the running command, as in a terminal.
                    if (event.key === Qt.Key_C && (event.modifiers & Qt.ControlModifier) && selectedText === "") {
                        page.session.interrupt()
                        event.accepted = true
                    }
                }
                Connections {
                    target: page.session
                    function onCompleted(line) { input.text = line; input.cursorPosition = input.length }
                }
            }
            Button {
                text: qsTr("Interrupt")
                enabled: input.enabled
                onClicked: page.session.interrupt()
                ToolTip.text: "Ctrl+C"
                ToolTip.visible: hovered
            }
        }
    }
}
