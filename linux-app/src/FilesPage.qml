import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import GoDeep 1.0

// Volumes and files. godeep sends the page (ui.view "files") and decides
// what a click or a typed path means.
ScrollView {
    id: page
    clip: true
    contentWidth: availableWidth

    GoDeepView {
        id: filesView
        view: "files"
        width: page.availableWidth - 32
        x: 16
        y: 16
        height: implicitHeight
    }

    Label {
        visible: filesView.error !== ""
        text: filesView.error
        color: "#e5484d"
        wrapMode: Text.Wrap
        width: page.availableWidth - 32
        x: 16
        y: filesView.y + filesView.height + 8
    }
}
