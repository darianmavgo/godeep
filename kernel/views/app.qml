import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
ColumnLayout {
  objectName: "root"
  Label { objectName: "status_left"; text: {{.Board}} + " · " + {{.Note}} }
  Button { objectName: "nav_stage"; text: "Stage" }
  {{if .IsStage}}
  Label { objectName: "stage_caption"; text: {{.StageCaption}} }
  {{end}}
}
