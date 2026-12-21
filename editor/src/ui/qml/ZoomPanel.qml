import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Controls.impl
import Reel.Ui

ColumnLayout {
    id: root
    spacing: theme.space.panelGap
    property var selected: {
        for (let i=0;i<editor.zooms.length;i++) if (editor.zooms[i].id === editor.selectedZoomId) return editor.zooms[i]
        return null
    }
    readonly property bool readOnly: !!(root.selected && root.selected.baked === true)
    readonly property int removableCount: {
        let count = 0
        for (let i = 0; i < editor.selectedZoomIds.length; ++i) {
            const id = editor.selectedZoomIds[i]
            for (let j = 0; j < editor.zooms.length; ++j) {
                if (editor.zooms[j].id === id) {
                    if (editor.zooms[j].baked !== true) count++
                    break
                }
            }
        }
        return count
    }
    readonly property var zoomStyle: editor.project.zoomStyle
    readonly property var motionPresets: [[2.6,170,44], [2.25,200,40], [1.4,300,34]]
    readonly property var motionCaptions: [
        "Smooth — relaxed movement with a gentle settle.",
        "Default — balanced movement for most recordings.",
        "Snappy — quick response with a crisp settle."
    ]
    function motionIndex() {
        const spring = zoomStyle.spring
        for (let i = 0; i < motionPresets.length; ++i) {
            const p = motionPresets[i]
            if (Math.abs(spring.mass-p[0]) < .001 && Math.abs(spring.stiffness-p[1]) < .001 && Math.abs(spring.damping-p[2]) < .001) return i
        }
        return -1
    }
    OmEmptyState {
        visible: root.selected === null
        iconSource: "qrc:/reel/assets/icons/lucide/zoom-in.svg"
        title: "No zoom selected"
        hint: "Pick one on the timeline, or press"
        key: "Z"
    }
    ColumnLayout {
        visible: root.selected !== null
        Layout.fillWidth: true
        spacing: theme.space.panelGap
        Label {
            visible: root.readOnly
            Layout.fillWidth: true
            text: "This zoom is baked into the recording and is read-only."
            color: theme.textMuted
            font.pixelSize: theme.type.small
            wrapMode: Text.WordWrap
        }
        ColumnLayout {
            Layout.fillWidth: true
            spacing: 4
            RowLayout {
                Layout.fillWidth: true
                PanelLabel { text: "Level"; Layout.fillWidth: true }
                PanelValue { text: root.selected ? Number(root.selected.level).toFixed(1) + "×" : ""; live: levelSlider.pressed }
            }
            EditorSlider {
                id: levelSlider
                Layout.fillWidth: true
                Layout.leftMargin: -7; Layout.rightMargin: -7
                enabled: !root.readOnly
                from: 1; to: 4; stepSize: 0.05; value: root.selected ? root.selected.level : 2
                onPressedChanged: pressed ? editor.beginCoalescedEdit("zoom-level") : editor.endCoalescedEdit()
                onMoved: editor.setZoomLevel(editor.selectedZoomId, value, true)
            }
        }
        OmSettingRow {
            label: "Focus"
            OmButtonGroup {
                Layout.preferredWidth: 150
                enabled: !root.readOnly
                opacity: root.readOnly ? .55 : 1
                options: [{label: "Auto", value: "auto"}, {label: "Manual", value: "manual"}]
                value: editor.pickingZoomTarget || (root.selected && typeof root.selected.target === "object") ? "manual" : "auto"
                onChanged: value => value === "auto" ? editor.setZoomTarget(editor.selectedZoomId, "auto")
                                                     : editor.setPickingZoomTarget(true)
            }
        }
        RowLayout {
            Layout.fillWidth: true
            spacing: 8
            EditorButton {
                Layout.fillWidth: true
                enabled: !root.readOnly
                text: editor.pickingZoomTarget ? "Click the preview…" : "Pick point"
                icon.source: "qrc:/reel/assets/icons/lucide/mouse-pointer-2.svg"
                selected: editor.pickingZoomTarget
                onClicked: editor.setPickingZoomTarget(!editor.pickingZoomTarget)
            }
            EditorButton {
                Layout.fillWidth: true
                enabled: root.removableCount > 0
                text: root.removableCount > 1 ? "Remove " + root.removableCount : "Remove"
                icon.source: "qrc:/reel/assets/icons/lucide/trash-2.svg"
                destructive: true
                onClicked: editor.removeSelectedZooms()
            }
        }
    }
    OmSeparator { Layout.fillWidth: true; Layout.topMargin: 2 }
    PanelHeading { text: "Motion" }
    OmButtonGroup {
        id: springPreset
        Layout.fillWidth: true
        options: [{label: "Smooth", value: 0}, {label: "Default", value: 1}, {label: "Snappy", value: 2}]
        value: root.motionIndex()
        onChanged: index => {
            let v = root.motionPresets[index]
            editor.beginCoalescedEdit("zoom-spring")
            editor.setProjectValue("zoomStyle.spring.mass", v[0], true)
            editor.setProjectValue("zoomStyle.spring.stiffness", v[1], true)
            editor.setProjectValue("zoomStyle.spring.damping", v[2], true)
            editor.endCoalescedEdit()
        }
    }
    Label {
        Layout.fillWidth: true
        text: root.motionIndex() >= 0 ? root.motionCaptions[root.motionIndex()] : "Custom spring."
        wrapMode: Text.WordWrap
        color: theme.textMuted
        font.pixelSize: theme.type.small
    }
    PanelSlider { Layout.fillWidth: true; label: "Motion blur"; path: "zoomStyle.motionBlur"; from: 0; to: 1; value: editor.project.zoomStyle.motionBlur; stepSize: .05; decimals: 2 }
    EditorSwitch { text: "Cut instead of glide"; description: "Jump straight in and out instead of animating"; checked: editor.project.zoomStyle.instantAnimation; onToggled: editor.setProjectValue("zoomStyle.instantAnimation", checked) }
    OmSeparator { Layout.fillWidth: true; Layout.topMargin: 2 }
    EditorButton {
        Layout.fillWidth: true
        text: "Regenerate zooms"
        icon.source: "qrc:/reel/assets/icons/lucide/sparkles.svg"
        onClicked: editor.regenerateZooms()
    }
}
