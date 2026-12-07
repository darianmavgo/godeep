import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Material
import QtQuick.Layouts

// What this godeep is and what it can do: catalog.get.
ScrollView {
    id: hub
    clip: true
    contentWidth: availableWidth

    readonly property var catalog: backend.catalog
    readonly property var ping: backend.ping

    // Commands grouped by category, in the order the kernel lists them.
    readonly property var groups: {
        const out = [];
        const index = {};
        for (const c of (catalog.commands || [])) {
            const key = c.category || qsTr("Other");
            if (!(key in index)) {
                index[key] = out.length;
                out.push({ name: key, commands: [] });
            }
            out[index[key]].commands.push(c);
        }
        return out;
    }

    ColumnLayout {
        width: hub.availableWidth
        spacing: 20

        Item { Layout.preferredHeight: 4 }

        ColumnLayout {
            Layout.leftMargin: 24
            Layout.rightMargin: 24
            spacing: 4
            Label { text: hub.catalog.board || ""; font.pixelSize: 22 }
            Label {
                opacity: 0.6
                text: qsTr("godeep %1 · %2/%3 · %4 · pid %5")
                        .arg(hub.ping.version || "")
                        .arg(hub.ping.goos || "").arg(hub.ping.goarch || "")
                        .arg(hub.ping.go_version || "")
                        .arg(hub.ping.host_pid || 0)
            }
        }

        // Counts
        Flow {
            Layout.fillWidth: true
            Layout.leftMargin: 24
            Layout.rightMargin: 24
            spacing: 12
            Repeater {
                model: [
                    { label: qsTr("Commands"), value: (hub.catalog.commands || []).length },
                    { label: qsTr("Volumes"), value: (hub.catalog.volumes || []).length },
                    { label: qsTr("Devices"), value: (hub.catalog.devices || []).length },
                    { label: qsTr("Ports"), value: (hub.catalog.ports || []).length },
                    { label: qsTr("Features"), value: (hub.catalog.features || []).length }
                ]
                delegate: Rectangle {
                    required property var modelData
                    width: 150; height: 72
                    radius: theme.radius
                    color: "#17171b"
                    border.color: "#24242a"
                    Column {
                        anchors.fill: parent
                        anchors.margins: 12
                        spacing: 2
                        Label { text: modelData.value.toLocaleString(Qt.locale(), 'f', 0); font.pixelSize: 24; color: theme.accent }
                        Label { text: modelData.label; opacity: 0.65 }
                    }
                }
            }
        }

        // Volumes
        Label { Layout.leftMargin: 24; text: qsTr("Volumes"); font.pixelSize: 16; font.bold: true }
        Flow {
            Layout.fillWidth: true
            Layout.leftMargin: 24
            Layout.rightMargin: 24
            spacing: 8
            Repeater {
                model: hub.catalog.volumes || []
                delegate: Rectangle {
                    required property var modelData
                    height: 30
                    width: volLabel.implicitWidth + 24
                    radius: Math.min(4, theme.radius)
                    color: "#17171b"
                    border.color: "#24242a"
                    Label {
                        id: volLabel
                        anchors.centerIn: parent
                        text: modelData.name + ":  " + (modelData.label || modelData.type) + (modelData.writable ? "" : "  " + qsTr("(read-only)"))
                    }
                }
            }
        }

        // Features
        Label {
            Layout.leftMargin: 24
            visible: (hub.catalog.features || []).length > 0
            text: qsTr("Features")
            font.pixelSize: 16
            font.bold: true
        }
        Repeater {
            model: hub.catalog.features || []
            delegate: RowLayout {
                required property var modelData
                Layout.leftMargin: 24
                Layout.rightMargin: 24
                spacing: 12
                Label { text: modelData.name; font.family: "monospace"; Layout.preferredWidth: 160 }
                Label { text: modelData.state; color: modelData.state === "on" ? theme.accent : Material.foreground; Layout.preferredWidth: 80 }
                Label { text: modelData.help; opacity: 0.6; Layout.fillWidth: true; elide: Text.ElideRight }
            }
        }

        // Commands
        Repeater {
            model: hub.groups
            delegate: ColumnLayout {
                required property var modelData
                Layout.fillWidth: true
                Layout.leftMargin: 24
                Layout.rightMargin: 24
                spacing: 8
                Label { text: modelData.name; font.pixelSize: 16; font.bold: true }
                Flow {
                    Layout.fillWidth: true
                    spacing: 6
                    Repeater {
                        model: modelData.commands
                        delegate: Rectangle {
                            required property var modelData
                            height: 28
                            width: cmdLabel.implicitWidth + 20
                            radius: Math.min(4, theme.radius)
                            color: cmdHover.hovered ? "#202026" : "#17171b"
                            border.color: "#24242a"
                            Label { id: cmdLabel; anchors.centerIn: parent; text: modelData.name; font.family: "monospace" }
                            HoverHandler { id: cmdHover }
                            ToolTip.visible: cmdHover.hovered && modelData.usage !== ""
                            ToolTip.text: modelData.usage
                            ToolTip.delay: 400
                        }
                    }
                }
            }
        }

        Item { Layout.preferredHeight: 16 }
    }
}
