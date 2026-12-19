import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ColumnLayout {
    objectName: "root"
    spacing: 8
    RowLayout {
        objectName: "toolbar"
        Button { objectName: "back"; text: "Back"; enabled: {{.CanBack}}; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "forward"; text: "Forward"; enabled: {{.CanForward}}; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "reload"; text: "Reload"; onClicked: godeep.input(objectName, "click", "") }
        TextField {
            objectName: "url"
            text: {{.URL}}
            placeholderText: "https://..."
            Layout.fillWidth: true
            onAccepted: godeep.input(objectName, "submit", text)
        }
        Button { objectName: "go"; text: "Go"; onClicked: godeep.input(objectName, "click", "") }
        Button { objectName: "devtools"; text: "DevTools"; onClicked: godeep.input(objectName, "click", "") }
    }
    Label { objectName: "title"; text: {{.Title}}; font.pixelSize: 15; font.bold: true }
    Label { objectName: "status"; text: {{.Status}}; opacity: 0.7; Layout.fillWidth: true }
}