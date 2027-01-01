import QtQuick
import QtQuick.Controls
import QtQuick.Effects
import Reel.Ui

FocusScope {
    id: root
    required property bool cropMode
    function grabPreview(callback) {
        previewFrame.grabToImage(callback, Qt.size(640, 360))
    }
    function formatTenths(seconds) {
        const tenths = Math.max(0, Math.round(seconds * 10))
        const minutes = Math.floor(tenths / 600)
        const remainder = tenths % 600
        const whole = Math.floor(remainder / 10)
        return String(minutes).padStart(2, "0") + ":"
             + String(whole).padStart(2, "0") + "." + (remainder % 10)
    }
    clip: true
    Rectangle { anchors.fill: parent; color: theme.canvas }
    MouseArea {
        anchors.fill: parent
        onPressed: root.forceActiveFocus()
    }

    Item {
        id: previewArea
        anchors.fill: parent
        anchors.leftMargin: 32
        anchors.rightMargin: 32
        anchors.topMargin: 28
        anchors.bottomMargin: 28

        Rectangle {
            id: shadowShape
            anchors.fill: previewFrame
            radius: theme.radius
            color: theme.surfaceRaised
            visible: false
            layer.enabled: true
        }
        MultiEffect {
            anchors.fill: previewFrame
            source: shadowShape
            shadowEnabled: true
            shadowColor: theme.shadow
            shadowOpacity: 1
            shadowBlur: 1
            blurMax: 40
            shadowVerticalOffset: 14
            shadowScale: .97
            autoPaddingEnabled: true
        }
        Rectangle {
        id: previewFrame
        anchors.centerIn: parent
        height: Math.min(parent.height, 620,
                         parent.width * editor.outputHeight / Math.max(1, editor.outputWidth))
        width: height * editor.outputWidth / Math.max(1, editor.outputHeight)
        color: theme.normalFill
        radius: theme.radius
        clip: true
        Item {
            id: scaled
            anchors.centerIn: parent
            width: editor.outputWidth
            height: editor.outputHeight
            scale: parent.width / width
            readonly property var selectedZoom: {
                for (let i = 0; i < editor.zooms.length; ++i)
                    if (editor.zooms[i].id === editor.selectedZoomId) return editor.zooms[i]
                return null
            }
            readonly property bool noBackground: editor.project.background.type === "none"
            readonly property real pad: noBackground ? 0 : Math.min(width, height) * editor.project.frame.padding
            readonly property real sourceAspect: (editor.sourceWidth * editor.project.crop.w)
                / Math.max(1, editor.sourceHeight * editor.project.crop.h)
            readonly property real videoWidth: noBackground ? width
                : Math.min(width - 2 * pad, (height - 2 * pad) * sourceAspect)
            readonly property real videoHeight: noBackground ? height : videoWidth / sourceAspect
            readonly property real frameX: (width - videoWidth) / 2
            readonly property real frameY: (height - videoHeight) / 2
            readonly property real zoomOriginX: frameX + editor.zoom.cx * videoWidth
            readonly property real zoomOriginY: frameY + editor.zoom.cy * videoHeight
            function targetFromScene(px, py) {
                const scale = Math.max(.0001, editor.zoom.scale)
                const rigidX = comp.zoom.rigid && comp.zoom.scale > 1.001
                    ? composition.rigidOffsetX * videoWidth : 0
                const rigidY = comp.zoom.rigid && comp.zoom.scale > 1.001
                    ? composition.rigidOffsetY * videoHeight : 0
                const baseX = zoomOriginX + (px - rigidX - zoomOriginX) / scale
                const baseY = zoomOriginY + (py - rigidY - zoomOriginY) / scale
                return { x: Math.max(0, Math.min(1, (baseX - frameX) / videoWidth)),
                         y: Math.max(0, Math.min(1, (baseY - frameY) / videoHeight)) }
            }
            Composition {
                id: composition
                anchors.fill: parent
                nativePreview: true
                Component.onCompleted: {
                    editor.attachVideoOutput(videoOutput)
                    editor.attachCameraVideoOutput(cameraVideoOutput)
                    editor.attachMediaVideoOutput(mediaVideoOutput)
                }
            }
            MouseArea {
                anchors.fill: parent
                enabled: editor.pickingZoomTarget
                cursorShape: Qt.CrossCursor
                onPressed: root.forceActiveFocus()
                onClicked: {
                    const point = scaled.targetFromScene(mouse.x, mouse.y)
                    editor.setZoomTargetFromPreview(point.x, point.y)
                }
            }
            Rectangle {
                id: manualTargetMarker
                readonly property bool pointTarget: !!scaled.selectedZoom && typeof scaled.selectedZoom.target === "object"
                // A manual segment follows the recorded keyframes, so show the
                // live zoom centre instead of the segment's fixed target.
                readonly property bool liveManual: !!scaled.selectedZoom && scaled.selectedZoom.manual === true
                visible: pointTarget || liveManual
                readonly property real targetX: liveManual ? Number(editor.zoom.cx)
                    : pointTarget ? Number(scaled.selectedZoom.target.x) : .5
                readonly property real targetY: liveManual ? Number(editor.zoom.cy)
                    : pointTarget ? Number(scaled.selectedZoom.target.y) : .5
                readonly property real rigidX: comp.zoom.rigid && comp.zoom.scale > 1.001
                    ? composition.rigidOffsetX * scaled.videoWidth : 0
                readonly property real rigidY: comp.zoom.rigid && comp.zoom.scale > 1.001
                    ? composition.rigidOffsetY * scaled.videoHeight : 0
                x: scaled.zoomOriginX + editor.zoom.scale * (scaled.frameX + targetX * scaled.videoWidth - scaled.zoomOriginX) - width / 2 + rigidX
                y: scaled.zoomOriginY + editor.zoom.scale * (scaled.frameY + targetY * scaled.videoHeight - scaled.zoomOriginY) - height / 2 + rigidY
                width: 18 / scaled.scale
                height: width
                radius: width / 2
                color: theme.accentSoft
                border.width: 2 / scaled.scale
                border.color: theme.accent
                z: 20
                Rectangle { anchors.centerIn: parent; width: 4 / scaled.scale; height: width; radius: width / 2; color: theme.accent }
            }
            Rectangle {
                id: cropRect
                visible: root.cropMode
                x: editor.project.crop.x * parent.width
                y: editor.project.crop.y * parent.height
                width: editor.project.crop.w * parent.width
                height: editor.project.crop.h * parent.height
                color: "transparent"
                border.color: theme.accent
                border.width: 3 / scaled.scale
                property real handleSize: 16 / scaled.scale
                Repeater {
                    model: [{x:0,y:0,corner:0},{x:1,y:0,corner:1},{x:0,y:1,corner:2},{x:1,y:1,corner:3}]
                    delegate: Rectangle {
                        id: cropHandle
                        required property var modelData
                        width: cropRect.handleSize; height: width; radius: theme.smallRadius / scaled.scale
                        x: modelData.x * cropRect.width - width / 2
                        y: modelData.y * cropRect.height - height / 2
                        color: theme.accent
                        border.width: 1 / scaled.scale
                        border.color: theme.accentForeground
                        scale: cropDrag.containsMouse || cropDrag.pressed ? 1.15 : 1
                        transformOrigin: Item.Center
                        Behavior on scale {
                            enabled: !editor.loading
                            NumberAnimation { duration: 140; easing.type: Easing.OutCubic }
                        }
                        Rectangle {
                            anchors.fill: parent
                            anchors.margins: -6 / scaled.scale
                            radius: Math.max(cropHandle.radius, height / 2)
                            color: Qt.alpha(theme.accent, .30)
                            opacity: cropDrag.pressed ? 1 : 0
                            z: -1
                            Behavior on opacity {
                                enabled: !editor.loading
                                NumberAnimation { duration: 120; easing.type: Easing.OutCubic }
                            }
                        }
                        MouseArea {
                            id: cropDrag
                            anchors.fill: parent
                            drag.target: parent
                            hoverEnabled: true
                            cursorShape: modelData.corner === 0 || modelData.corner === 3
                                ? Qt.SizeBDiagCursor : Qt.SizeFDiagCursor
                            onPressed: editor.beginCoalescedEdit("crop")
                            onPositionChanged: {
                                if (!pressed) return
                                let px = Math.max(0, Math.min(scaled.width, cropRect.x + parent.x + parent.width / 2))
                                let py = Math.max(0, Math.min(scaled.height, cropRect.y + parent.y + parent.height / 2))
                                let left = modelData.x === 0 ? px / scaled.width : editor.project.crop.x
                                let top = modelData.y === 0 ? py / scaled.height : editor.project.crop.y
                                let right = modelData.x === 1 ? px / scaled.width : editor.project.crop.x + editor.project.crop.w
                                let bottom = modelData.y === 1 ? py / scaled.height : editor.project.crop.y + editor.project.crop.h
                                if (right - left >= 0.05 && bottom - top >= 0.05) {
                                    editor.setProjectValue("crop.x", left, true)
                                    editor.setProjectValue("crop.y", top, true)
                                    editor.setProjectValue("crop.w", right - left, true)
                                    editor.setProjectValue("crop.h", bottom - top, true)
                                }
                            }
                            onReleased: editor.endCoalescedEdit()
                            onCanceled: editor.endCoalescedEdit()
                        }
                    }
                }
            }
        }
        Rectangle {
            anchors.fill: parent
            color: "transparent"
            border.color: Qt.alpha("white", theme.dark ? .06 : 0)
            border.width: 1
            radius: theme.radius
            z: 30
        }
        Item {
            anchors.horizontalCenter: parent.horizontalCenter
            anchors.top: previewFrame.top
            anchors.topMargin: 14
            width: pickHint.implicitWidth + 36
            height: 32
            z: 40
            opacity: editor.pickingZoomTarget ? 1 : 0
            visible: opacity > 0
            scale: editor.pickingZoomTarget ? 1 : .94
            Behavior on opacity { NumberAnimation { duration: 160; easing.type: Easing.OutCubic } }
            Behavior on scale { NumberAnimation { duration: 220; easing.type: Easing.OutBack } }
            OmPopupCard { anchors.fill: parent; padding: 0; radius: theme.controlRadius }
            Row {
                anchors.centerIn: parent
                spacing: 8
                Rectangle {
                    anchors.verticalCenter: parent.verticalCenter
                    width: 8; height: 8; radius: 4
                    color: theme.accent
                    SequentialAnimation on opacity {
                        running: editor.pickingZoomTarget
                        loops: Animation.Infinite
                        NumberAnimation { from: 1; to: .3; duration: 650; easing.type: Easing.InOutSine }
                        NumberAnimation { from: .3; to: 1; duration: 650; easing.type: Easing.InOutSine }
                    }
                }
                Label {
                    id: pickHint
                    anchors.verticalCenter: parent.verticalCenter
                    text: "Click where the zoom should center"
                    color: theme.textStrong
                    font.pixelSize: theme.type.body
                    font.weight: Font.Medium
                }
            }
        }
        Item {
            id: importNotice
            objectName: "importNotice"
            anchors.horizontalCenter: parent.horizontalCenter
            anchors.top: previewFrame.top
            anchors.topMargin: 14
            visible: editor.importing || editor.importError.length > 0
            width: Math.min(previewFrame.width - 28, importRow.implicitWidth + 32)
            height: 32
            z: 40
            OmPopupCard { anchors.fill: parent; padding: 0; radius: theme.controlRadius }
            Row {
                id: importRow
                anchors.centerIn: parent
                width: Math.min(implicitWidth, importNotice.width - 32)
                spacing: 8
                Rectangle {
                    anchors.verticalCenter: parent.verticalCenter
                    width: 8; height: 8; radius: 4
                    color: editor.importError.length > 0 ? theme.record : theme.accent
                    SequentialAnimation on opacity {
                        running: editor.importing
                        loops: Animation.Infinite
                        NumberAnimation { from: 1; to: .3; duration: 650; easing.type: Easing.InOutSine }
                        NumberAnimation { from: .3; to: 1; duration: 650; easing.type: Easing.InOutSine }
                    }
                }
                Label {
                    width: Math.min(implicitWidth, importNotice.width - 32 - 16
                        - (dismissImport.visible ? dismissImport.width + importRow.spacing : 0))
                    anchors.verticalCenter: parent.verticalCenter
                    elide: Text.ElideRight
                    text: editor.importing ? "Adding clip…" : editor.importError
                    color: theme.textStrong
                    font.pixelSize: theme.type.body
                    font.weight: Font.Medium
                }
                IconToolButton {
                    id: dismissImport
                    visible: !editor.importing
                    anchors.verticalCenter: parent.verticalCenter
                    width: 20; height: 20
                    icon.source: "qrc:/reel/assets/icons/lucide/x.svg"
                    icon.width: 14; icon.height: 14
                    Accessible.name: "Dismiss"
                    onClicked: editor.clearImportError()
                }
            }
        }
        }
    }
}
