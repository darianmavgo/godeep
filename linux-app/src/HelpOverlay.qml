import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Material
import QtQuick.Layouts

// Every shortcut, on ? (or F1). Esc or ? again closes it.
Rectangle {
    color: Qt.rgba(0, 0, 0, 0.72)

    readonly property var shortcuts: [
        ["Ctrl+1 … Ctrl+8", qsTr("Hub, Shell, Files, Processes, Devices, Kernel Log, Focus, Notes")],
        ["Ctrl+L", qsTr("The Banquet bar (in Notes)")],
        ["Alt+Up / Alt+Down", qsTr("Previous / next row in the navigator")],
        ["Ctrl+T", qsTr("New shell")],
        ["Ctrl+W", qsTr("Close shell")],
        ["Ctrl+PgUp / Ctrl+PgDown", qsTr("Previous / next shell")],
        ["Ctrl+L", qsTr("Clear the shell")],
        ["Ctrl+C", qsTr("Interrupt the running command")],
        ["Tab", qsTr("Complete the command")],
        ["Up / Down", qsTr("Command history")],
        ["Delete", qsTr("Stop the selected process")],
        ["Ctrl+R", qsTr("Retry connecting")],
        ["? / F1", qsTr("Show or hide shortcuts")],
        ["Q / Ctrl+Q", qsTr("Close the window (godeep keeps running in the tray)")]
    ]

    MouseArea { anchors.fill: parent; onClicked: parent.visible = false }

    Rectangle {
        anchors.centerIn: parent
        width: Math.min(parent.width - 64, 620)
        height: grid.implicitHeight + 48
        radius: theme.radius
        color: "#17171b"
        border.color: "#2a2a30"

        GridLayout {
            id: grid
            anchors.fill: parent
            anchors.margins: 24
            columns: 2
            columnSpacing: 24
            rowSpacing: 10
            Repeater {
                model: shortcuts.length * 2
                delegate: Label {
                    required property int index
                    readonly property var entry: shortcuts[Math.floor(index / 2)]
                    text: index % 2 === 0 ? entry[0] : entry[1]
                    font.family: index % 2 === 0 ? theme.mono : Qt.application.font.family
                    color: index % 2 === 0 ? theme.accent : Material.foreground
                    Layout.fillWidth: index % 2 === 1
                    wrapMode: Text.Wrap
                }
            }
        }
    }
}
