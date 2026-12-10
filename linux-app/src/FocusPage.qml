import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import GoDeep 1.0

// The site blocker. godeep sends the whole page (ui.view "focus", its
// qml/template in kernel/views/focus.qml) and then patches to it by
// objectName; what is clicked or typed goes back with ui.input and godeep
// decides what it means. Nothing about Focus lives here.
ScrollView {
    id: page
    clip: true
    contentWidth: availableWidth

    GoDeepView {
        id: focusView
        view: "focus"
        width: page.availableWidth - 32
        x: 16
        y: 16
        height: implicitHeight
    }

    Label {
        visible: focusView.error !== ""
        text: focusView.error
        color: "#e5484d"
        wrapMode: Text.Wrap
        width: page.availableWidth - 32
        x: 16
        y: focusView.y + focusView.height + 8
    }
}
