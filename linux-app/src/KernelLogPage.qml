import QtQuick
import QtQuick.Controls
import QtQuick.Controls.Material
import QtQuick.Layouts

// godeep's kernel log, live (dmesg.subscribe).
ColumnLayout {
    spacing: 0

    Rectangle {
        Layout.fillWidth: true
        Layout.preferredHeight: 44
        color: "#121215"
        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 16
            anchors.rightMargin: 12
            CheckBox { id: follow; text: qsTr("Follow"); checked: true }
            Item { Layout.fillWidth: true }
            Button { text: qsTr("Clear"); onClicked: backend.clearKernelLog() }
        }
    }

    ScrollView {
        Layout.fillWidth: true
        Layout.fillHeight: true
        clip: true
        ScrollBar.horizontal.policy: ScrollBar.AlwaysOff
        TextArea {
            readOnly: true
            selectByMouse: true
            wrapMode: TextEdit.WrapAnywhere
            font.family: "monospace"
            font.pixelSize: 13
            text: backend.kernelLog
            background: Rectangle { color: "#0e0e10" }
            leftPadding: 16
            rightPadding: 16
            topPadding: 12
            onTextChanged: if (follow.checked) cursorPosition = length
        }
    }
}
