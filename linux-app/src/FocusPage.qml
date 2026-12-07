import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Material
import QtQuick.Layouts

// The site blocker (focus.status / focus.action). Type or paste sites
// (cnn.com, a URL, a list) and press Enter to block them; Shift+Enter
// allows them. The quick-block buttons come from ui_targets'
// focus_presets, the same list the Windows and Mac apps show.
ColumnLayout {
    id: page
    spacing: 0

    readonly property bool active: backend.focus.active === true
    readonly property var blocked: backend.focus.blocked_hosts || []
    readonly property var allowed: backend.focus.allowed_hosts || []

    function add(action) {
        if (sites.text.trim() === "")
            return;
        backend.focusAction(action, sites.text);
    }

    // Clear the box once something was added; keep it after an error so a
    // typo can be fixed.
    Connections {
        target: backend
        function onFocusChanged() {
            if (!backend.focusError && backend.focusMessage !== "")
                sites.text = "";
        }
        function onPageChanged() {
            if (backend.page === "focus")
                sites.forceActiveFocus();
        }
    }

    Rectangle {
        Layout.fillWidth: true
        Layout.preferredHeight: 48
        color: "#121215"
        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 16
            anchors.rightMargin: 12
            spacing: 8
            Rectangle { width: 9; height: 9; radius: 4.5; color: page.active ? theme.accent : "#6b6b70" }
            Label {
                Layout.fillWidth: true
                text: page.active
                      ? qsTr("Focus on until %1 (locked)").arg(backend.focus.ends_at)
                      : qsTr("Focus off")
                font.bold: true
            }
            TextField { id: spec; text: "25m"; implicitWidth: 120; placeholderText: qsTr("25m or until 17:00") }
            Button {
                text: page.active ? qsTr("Stop") : qsTr("Start")
                highlighted: !page.active
                onClicked: backend.focusAction(page.active ? "stop" : "start", "", spec.text)
            }
        }
    }

    RowLayout {
        Layout.fillWidth: true
        Layout.leftMargin: 16
        Layout.rightMargin: 12
        Layout.topMargin: 10
        spacing: 8
        TextField {
            id: sites
            Layout.fillWidth: true
            font.family: "monospace"
            placeholderText: qsTr("Sites to block or allow: cnn.com, https://x.com/home, …")
            Keys.onReturnPressed: (event) => page.add(event.modifiers & Qt.ShiftModifier ? "allow" : "block")
            Keys.onEnterPressed: (event) => page.add(event.modifiers & Qt.ShiftModifier ? "allow" : "block")
        }
        Button { text: qsTr("Block"); highlighted: true; enabled: sites.text.trim() !== ""; onClicked: page.add("block") }
        Button { text: qsTr("Allow"); enabled: sites.text.trim() !== ""; onClicked: page.add("allow") }
    }

    Flow {
        Layout.fillWidth: true
        Layout.leftMargin: 16
        Layout.rightMargin: 12
        Layout.topMargin: 6
        spacing: 6
        visible: backend.focusPresets.length > 0
        Label { text: qsTr("Quick block:"); opacity: 0.6; height: 32; verticalAlignment: Text.AlignVCenter }
        Repeater {
            model: backend.focusPresets
            delegate: Button {
                required property string modelData
                text: "+ " + modelData
                flat: true
                onClicked: backend.focusAction("block", modelData)
            }
        }
    }

    Label {
        Layout.fillWidth: true
        Layout.leftMargin: 16
        Layout.rightMargin: 12
        Layout.topMargin: 4
        visible: backend.focusMessage !== ""
        text: backend.focusMessage
        color: backend.focusError ? "#ff7a7a" : theme.accent
        wrapMode: Text.Wrap
        font.pixelSize: 12
    }

    Label {
        Layout.fillWidth: true
        Layout.leftMargin: 16
        Layout.topMargin: 2
        visible: (backend.focus.host_note || "") !== ""
        text: backend.focus.host_note || ""
        opacity: 0.55
        font.pixelSize: 11
        wrapMode: Text.Wrap
    }

    // The two lists side by side. Click a site to remove it (unblock is
    // refused while a block runs; godeep says so).
    RowLayout {
        Layout.fillWidth: true
        Layout.fillHeight: true
        Layout.margins: 16
        spacing: 16
        Repeater {
            model: [
                { title: qsTr("Blocked (%1)").arg(page.blocked.length), hosts: page.blocked, remove: "unblock" },
                { title: qsTr("Allowed exceptions (%1)").arg(page.allowed.length), hosts: page.allowed, remove: "unallow" }
            ]
            delegate: ColumnLayout {
                required property var modelData
                Layout.fillWidth: true
                Layout.fillHeight: true
                Label { text: modelData.title; font.bold: true; opacity: 0.7 }
                ListView {
                    id: hosts
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    clip: true
                    model: modelData.hosts
                    property string removeAction: modelData.remove
                    ScrollBar.vertical: ScrollBar {}
                    delegate: Rectangle {
                        required property string modelData
                        width: hosts.width
                        height: 30
                        color: hover.hovered ? "#18181c" : "transparent"
                        HoverHandler { id: hover }
                        RowLayout {
                            anchors.fill: parent
                            anchors.leftMargin: 8
                            Label { text: modelData; font.family: "monospace"; Layout.fillWidth: true; elide: Text.ElideRight }
                            ToolButton {
                                text: "✕"
                                visible: hover.hovered
                                onClicked: backend.focusAction(hosts.removeAction, modelData)
                                ToolTip.text: qsTr("Remove")
                                ToolTip.visible: hovered
                            }
                        }
                    }
                }
            }
        }
    }
}
