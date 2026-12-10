import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

Rectangle {
    objectName: "root"
    color: "#0e0e10"
    implicitHeight: 480
    ColumnLayout {
        anchors.fill: parent
        spacing: 0
{{template "frame.bar" .Frame}}
        RowLayout {
            objectName: "body"
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: 0
{{template "frame.nav" .Frame}}
            ColumnLayout {
                objectName: "content"
                Layout.fillWidth: true
                Layout.fillHeight: true
                spacing: 0
                ScrollView {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    contentWidth: availableWidth
                    TextArea {
                        objectName: {{.EditorID}}
                        text: {{.EditorText}}
                        placeholderText: "Start typing. The first line is the note's title."
                        placeholderTextColor: "#6b6b70"
                        wrapMode: TextEdit.Wrap
                        font.pixelSize: 15
                        color: "#e8e8ea"
                        selectionColor: Qt.alpha(theme.accent, 0.35)
                        selectedTextColor: "#ffffff"
                        leftPadding: 32
                        rightPadding: 32
                        topPadding: 24
                        bottomPadding: 24
                        selectByMouse: true
                        background: Item {}
                        onTextChanged: if (activeFocus) godeep.input(objectName, "change", text)
                        Component.onCompleted: if (visible) { forceActiveFocus(); cursorPosition = length }
                    }
                }
            }
        }
{{template "frame.status" .Frame}}
    }
}
