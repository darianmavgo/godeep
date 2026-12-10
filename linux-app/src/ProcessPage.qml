import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Material
import QtQuick.Layouts

// godeep's processes (proc.list), refreshed every second while shown.
ColumnLayout {
    id: page
    spacing: 0

    // No real pid: the Go runtime row reports -1.
    property int selectedPid: -1000
    onSelectedPidChanged: backend.refreshGoroutines(selectedPid)
    readonly property var columns: [
        { key: "pid", title: qsTr("PID"), width: 70 },
        { key: "ppid", title: qsTr("PPID"), width: 70 },
        { key: "name", title: qsTr("Name"), width: 0 },
        { key: "state", title: qsTr("State"), width: 100 },
        { key: "uptime", title: qsTr("Uptime"), width: 90 },
        { key: "goroutines", title: qsTr("Goroutines"), width: 100 },
        { key: "goroutine_states", title: qsTr("Waiting on"), width: 240 }
    ]

    function widthOf(col, total) {
        if (col.width > 0)
            return col.width;
        let fixed = 0;
        for (const c of columns) fixed += c.width;
        return Math.max(160, total - fixed - 32);
    }

    Shortcut {
        sequence: "Delete"; enabled: backend.page === "procs" && page.selectedPid > 1; context: Qt.ApplicationShortcut
        onActivated: backend.killProcess(page.selectedPid)
    }

    Rectangle {
        Layout.fillWidth: true
        Layout.preferredHeight: 44
        color: "#121215"
        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 16
            anchors.rightMargin: 12
            Label {
                Layout.fillWidth: true
                text: qsTr("%n processes", "", backend.processes.length)
                opacity: 0.7
            }
            Button {
                text: qsTr("Stop process")
                enabled: page.selectedPid > 1
                onClicked: backend.killProcess(page.selectedPid)
                ToolTip.text: qsTr("Delete")
                ToolTip.visible: hovered
            }
        }
    }

    // Header
    Row {
        Layout.fillWidth: true
        Layout.leftMargin: 16
        Layout.topMargin: 8
        Layout.bottomMargin: 4
        Repeater {
            model: page.columns
            delegate: Label {
                required property var modelData
                width: page.widthOf(modelData, list.width)
                rightPadding: 12
                text: modelData.title
                font.bold: true
                opacity: 0.6
                elide: Text.ElideRight
            }
        }
    }

    ListView {
        id: list
        Layout.fillWidth: true
        Layout.fillHeight: true
        clip: true
        model: backend.processes
        ScrollBar.vertical: ScrollBar {}
        delegate: Rectangle {
            id: row
            required property var modelData
            width: list.width
            height: 30
            color: modelData.numeric_pid === page.selectedPid ? Qt.alpha(theme.accent, 0.18) : rowHover.hovered ? "#18181c" : "transparent"
            HoverHandler { id: rowHover }
            TapHandler { onTapped: page.selectedPid = row.modelData.numeric_pid }
            Row {
                anchors.verticalCenter: parent.verticalCenter
                x: 16
                Repeater {
                    model: page.columns
                    delegate: Label {
                        required property var modelData
                        width: page.widthOf(modelData, list.width)
                        text: String(row.modelData[modelData.key] ?? "")
                        font.family: modelData.key === "name" ? theme.mono : Qt.application.font.family
                        elide: Text.ElideRight
                        rightPadding: 12
                        opacity: modelData.key === "goroutine_states" ? 0.65 : 1
                    }
                }
            }
        }
    }

    // Goroutines of the selected process (proc.goroutines).
    Rectangle {
        Layout.fillWidth: true
        Layout.preferredHeight: page.selectedPid > 0 ? 200 : 36
        color: "#121215"
        ColumnLayout {
            anchors.fill: parent
            anchors.margins: 8
            spacing: 4
            Label {
                text: page.selectedPid > 0
                      ? qsTr("%n goroutines in pid %1", "", backend.goroutines.length).arg(page.selectedPid)
                      : qsTr("Select a process to see its goroutines")
                opacity: 0.7
            }
            ListView {
                Layout.fillWidth: true
                Layout.fillHeight: true
                visible: page.selectedPid > 0
                clip: true
                model: backend.goroutines
                delegate: Label {
                    required property var modelData
                    width: ListView.view.width
                    text: modelData.gid + "  " + modelData.state + "  " + (modelData["function"] || "")
                          + (modelData.waiting ? "  ·  " + modelData.waiting : "")
                    font.family: theme.mono
                    font.pixelSize: 12
                    elide: Text.ElideRight
                    opacity: 0.9
                }
            }
        }
    }
}
