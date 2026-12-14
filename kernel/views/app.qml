import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
ColumnLayout {
  objectName: "root"
  Label { objectName: "status_left"; text: {{.Board}} + " · " + {{.Note}} }
}
