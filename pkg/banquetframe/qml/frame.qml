{{/*
The Banquet bar frame's parts for Qt (godeep-ui, linux-app). A view's
template places them around its own content; .Frame is banquetframe.Data.
They look like banquetframe's Gio drawing: #0e0e10 content, #141417 bar and
navigator, #24242a rules, the accent at 18% behind the selected row.

A part must not refer to an id outside itself: godeep may replace any
component that has an objectName, and the new one is made on its own.
*/}}{{define "frame.button"}}
            ToolButton {
                objectName: {{.ID}}
                text: {{.Label}}
                enabled: {{not .Disabled}}
                checked: {{.On}}
                font.pixelSize: 13
                implicitHeight: 28
                onClicked: godeep.input(objectName, "click", "")
                background: Rectangle {
                    radius: Math.min(4, theme.radius)
                    color: parent.checked ? Qt.alpha(theme.accent, 0.18) : parent.hovered ? "#1d1d22" : "transparent"
                }
            }
{{end}}{{define "frame.bar"}}
        Rectangle {
            objectName: "frame_bar"
            Layout.fillWidth: true
            // godeep.safeTop: the notch's band, when the window's top is in
            // it (linux-app/src/safearea.h); the bar's colour fills it.
            Layout.preferredHeight: 44 + godeep.safeTop
            color: "#141417"
            Rectangle { anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom; height: 1; color: "#24242a" }
            Rectangle { objectName: "frame_loading"; visible: {{.Loading}}; anchors.left: parent.left; anchors.bottom: parent.bottom; height: 2; width: parent.width / 2; color: theme.accent }
            RowLayout {
                objectName: "frame_tools"
                anchors.fill: parent
                anchors.topMargin: godeep.safeTop
                anchors.leftMargin: 8
                anchors.rightMargin: 10
                spacing: 2
                ToolButton {
                    objectName: "nav_toggle"
                    text: "≡"
                    checked: {{.ShowNav}}
                    font.pixelSize: 16
                    implicitWidth: 28
                    implicitHeight: 28
                    onClicked: godeep.input(objectName, "click", "")
                    background: Rectangle {
                        radius: Math.min(4, theme.radius)
                        color: parent.checked ? Qt.alpha(theme.accent, 0.18) : parent.hovered ? "#1d1d22" : "transparent"
                    }
                }
{{range .Leading}}{{template "frame.button" .}}{{end}}
                TextField {
                    id: bar
                    objectName: {{.BarID}}
                    text: {{.Address}}
                    Layout.fillWidth: true
                    Layout.leftMargin: 6
                    Layout.rightMargin: 6
                    implicitHeight: 28
                    topPadding: 0
                    bottomPadding: 0
                    leftPadding: 10
                    rightPadding: 10
                    verticalAlignment: TextInput.AlignVCenter
                    font.family: theme.mono
                    font.pixelSize: 13
                    color: "#e8e8ea"
                    selectByMouse: true
                    // Its own hint: Material's placeholder floats over the text.
                    Label { text: {{.Placeholder}}; visible: parent.length === 0; x: parent.leftPadding; anchors.verticalCenter: parent.verticalCenter; font: parent.font; color: "#8b8b92" }
                    background: Rectangle {
                        radius: Math.min(4, theme.radius)
                        color: "#17171b"
                        border.color: parent.activeFocus ? theme.accent : "#24242a"
                    }
                    onAccepted: { godeep.input(objectName, "submit", text); focus = false }
                    onTextEdited: godeep.input(objectName, "change", text)
                    Keys.onEscapePressed: { focus = false; godeep.input(objectName, "escape", "") }
                    Shortcut {
                        sequence: "Ctrl+L"
                        enabled: bar.visible
                        context: Qt.ApplicationShortcut
                        onActivated: { bar.forceActiveFocus(); bar.selectAll() }
                    }
                }
                Rectangle {
                    objectName: "frame_meta"
                    visible: {{ne .Meta ""}}
                    implicitWidth: meta.implicitWidth + 16
                    implicitHeight: 24
                    radius: Math.min(4, theme.radius)
                    color: "#17171b"
                    border.color: "#24242a"
                    Label { id: meta; anchors.centerIn: parent; text: {{.Meta}}; font.family: theme.mono; font.pixelSize: 12; color: theme.accent }
                }
{{range .Trailing}}{{template "frame.button" .}}{{end}}
{{range .ShortcutsOf}}                Shortcut {
                    sequence: {{.Shortcut}}
                    enabled: bar.visible
                    context: Qt.ApplicationShortcut
                    onActivated: godeep.input({{.ID}}, "click", "")
                }
{{end}}            }
        }
{{end}}{{define "frame.nav"}}
            Rectangle {
                id: frameNav
                objectName: "frame_nav"
                visible: {{.ShowNav}}
                Layout.preferredWidth: 220
                Layout.fillHeight: true
                color: "#141417"
                Rectangle { anchors.right: parent.right; anchors.top: parent.top; anchors.bottom: parent.bottom; width: 1; color: "#24242a" }
                Shortcut { sequence: "Alt+Down"; enabled: frameNav.visible; context: Qt.ApplicationShortcut; onActivated: godeep.input("nav", "next", "") }
                Shortcut { sequence: "Alt+Up"; enabled: frameNav.visible; context: Qt.ApplicationShortcut; onActivated: godeep.input("nav", "prev", "") }
                ColumnLayout {
                    anchors.fill: parent
                    anchors.leftMargin: 8
                    anchors.rightMargin: 9
                    anchors.topMargin: 10
                    anchors.bottomMargin: 8
                    spacing: 0
                    Label { objectName: "frame_title"; text: {{.Title}}; font.pixelSize: 18; font.bold: true; color: "#e8e8ea"; Layout.leftMargin: 4; Layout.bottomMargin: 8 }
                    TextField {
                        objectName: {{.FilterID}}
                        text: {{.FilterText}}
                        Layout.fillWidth: true
                        implicitHeight: 26
                        topPadding: 0
                        bottomPadding: 0
                        leftPadding: 8
                        rightPadding: 8
                        verticalAlignment: TextInput.AlignVCenter
                        font.pixelSize: 12
                        color: "#e8e8ea"
                        selectByMouse: true
                        Label { text: {{.NavHint}}; visible: parent.length === 0; x: parent.leftPadding; anchors.verticalCenter: parent.verticalCenter; font: parent.font; color: "#8b8b92" }
                        background: Rectangle {
                            radius: Math.min(4, theme.radius)
                            color: "#0e0e10"
                            border.color: parent.activeFocus ? theme.accent : "#24242a"
                        }
                        onTextEdited: godeep.input(objectName, "change", text)
                        Keys.onEscapePressed: { focus = false; godeep.input(objectName, "escape", "") }
                    }
                    ScrollView {
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        Layout.topMargin: 6
                        clip: true
                        contentWidth: availableWidth
                        ColumnLayout {
                            objectName: "frame_rows"
                            width: parent ? parent.width : 0
                            spacing: 1
                            Label { text: "Nothing matches."; visible: {{.Empty}}; color: "#8b8b92"; font.pixelSize: 12; Layout.leftMargin: 6; Layout.topMargin: 8 }
{{range .Nav}}{{if .Section}}                            RowLayout {
                                Layout.fillWidth: true
                                Layout.topMargin: 10
                                Layout.bottomMargin: 4
                                Layout.leftMargin: 6
                                Layout.rightMargin: 8
                                Label { text: {{.Section}}; font.pixelSize: 11; font.bold: true; color: "#8b8b92"; Layout.fillWidth: true }
                                Label { text: {{.Count}}; font.pixelSize: 11; font.family: theme.mono; color: "#8b8b92" }
                            }
{{else}}                            ItemDelegate {
                                objectName: {{.ID}}
                                Layout.fillWidth: true
                                implicitHeight: {{if .Detail}}44{{else}}28{{end}}
                                highlighted: {{.Active}}
                                enabled: {{.Pickable}}
                                leftPadding: 10
                                rightPadding: 8
                                onClicked: godeep.input(objectName, "click", "")
                                background: Rectangle {
                                    radius: Math.min(4, theme.radius)
                                    color: parent.highlighted ? Qt.alpha(theme.accent, 0.18) : parent.hovered ? "#1d1d22" : "transparent"
                                    Rectangle { visible: {{.Active}}; x: 0; y: 6; width: 3; height: parent.height - 12; color: theme.accent }
                                }
                                contentItem: RowLayout {
                                    spacing: 6
                                    ColumnLayout {
                                        Layout.fillWidth: true
                                        spacing: 2
                                        Label { text: {{.Label}}; font.pixelSize: 13; font.bold: {{.Active}}; color: "#e8e8ea"; elide: Text.ElideRight; Layout.fillWidth: true }
                                        Label { text: {{.Detail}}; visible: {{ne .Detail ""}}; font.pixelSize: 12; color: "#8b8b92"; elide: Text.ElideRight; Layout.fillWidth: true }
                                    }
                                    Rectangle {
                                        visible: {{ne .Count ""}}
                                        implicitWidth: children[0].implicitWidth + 10
                                        implicitHeight: children[0].implicitHeight + 2
                                        radius: 3
                                        color: {{if .Active}}theme.accent{{else}}"#17171b"{{end}}
                                        Label { anchors.centerIn: parent; text: {{.Count}}; font.family: theme.mono; font.pixelSize: 11; color: {{if .Active}}theme.accentForeground{{else}}"#8b8b92"{{end}} }
                                    }
                                }
                            }
{{end}}{{end}}                        }
                    }
                }
            }
{{end}}{{define "frame.status"}}
        Rectangle {
            objectName: "frame_status"
            Layout.fillWidth: true
            Layout.preferredHeight: 24
            color: "#141417"
            Rectangle { anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top; height: 1; color: "#24242a" }
            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: 12
                anchors.rightMargin: 12
                Label { objectName: "status"; text: {{.Status}}; font.pixelSize: 12; color: "#8b8b92"; elide: Text.ElideRight; Layout.fillWidth: true }
                Label { objectName: "status_right"; text: {{.StatusRight}}; font.family: theme.mono; font.pixelSize: 12; color: "#8b8b92" }
            }
        }
{{end}}
