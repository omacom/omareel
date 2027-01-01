import QtQuick
import QtQuick.Effects
import Reel

Item {
    id: composition
    // Preview-only access point. Exporter continues finding the same objectName.
    readonly property alias frameSource: frame.frameSource
    readonly property alias videoOutput: frame.videoOutput
    readonly property alias cameraFrameSource: cameraOverlay.cameraFrameSource
    readonly property alias cameraVideoOutput: cameraOverlay.cameraVideoOutput
    readonly property alias mediaVideoOutput: mediaLayer.videoOutput
    property bool nativePreview: false
    width: comp.outputWidth
    height: comp.outputHeight
    property real ref: height / 1080
    // The cursor keeps the size it had on screen: one logical screen pixel is captureScale
    // source pixels, and the (cropped) source is drawn at videoWidth output pixels. A small
    // region therefore gets a proportionally large cursor instead of a microscopic one.
    property real cursorRef: (comp.captureScale > 0 ? comp.captureScale : 1)
                             * videoWidth / Math.max(1, comp.sourceWidth * comp.project.crop.w)
    // The live rigid camera clamps its source box to the monitor, so the
    // pointer is centred only while the magnified view still fits. Mirror that
    // box clamp here; otherwise edge pointers are centred differently in the
    // editor than in the live view.
    readonly property real liveZoom: Math.max(1.0, comp.zoom.scale)
    readonly property real rigidBoxX: Math.min(0.5 - comp.zoom.cx * liveZoom, 0.0)
    readonly property real rigidBoxXClamped: rigidBoxX + liveZoom < 1.0 ? 1.0 - liveZoom : rigidBoxX
    readonly property real rigidBoxY: Math.min(0.5 - comp.zoom.cy * liveZoom, 0.0)
    readonly property real rigidBoxYClamped: rigidBoxY + liveZoom < 1.0 ? 1.0 - liveZoom : rigidBoxY
    readonly property real rigidOffsetX: rigidBoxXClamped + comp.zoom.cx * liveZoom - comp.zoom.cx
    readonly property real rigidOffsetY: rigidBoxYClamped + comp.zoom.cy * liveZoom - comp.zoom.cy
    property bool noBackground: comp.project.background.type === "none"
    property real pad: noBackground ? 0 : Math.min(width, height) * comp.project.frame.padding
    property real availableWidth: width - 2 * pad
    property real availableHeight: height - 2 * pad
    property real borderWidth: !noBackground && comp.project.frame.border.enabled
                               ? comp.project.frame.border.width * ref : 0
    property real sourceAspect: (comp.sourceWidth * comp.project.crop.w) / Math.max(1, comp.sourceHeight * comp.project.crop.h)
    property real videoWidth: noBackground ? width
        : Math.max(1, Math.min(availableWidth - 2 * borderWidth,
                              (availableHeight - 2 * borderWidth) * sourceAspect))
    property real videoHeight: noBackground ? height : videoWidth / sourceAspect
    readonly property bool cameraShown: comp.cameraAvailable && comp.cameraVisible
    // How far the current clip's layout has grown the camera to full frame.
    readonly property real cameraFull: cameraShown ? comp.layout.cameraFull : 0
    // An inserted video replaces the recording, its camera and keys while it plays.
    readonly property bool mediaActive: comp.media.active
    // Once the camera or an inserted video covers the canvas, nothing beneath needs drawing.
    readonly property bool screenCovered: cameraFull >= 1 || mediaActive
    readonly property bool backgroundCovered: cameraFull >= 1
        || (mediaActive && comp.media.ready && comp.media.fit !== "framed")
    clip: true

    Background {
        anchors.fill: parent
        visible: !composition.backgroundCovered
        settings: comp.project.background
        softwareRendering: comp.softwareRendering
        loadAsynchronously: composition.nativePreview
    }

    Item {
        id: stage
        anchors.fill: parent
        visible: !composition.screenCovered
        layer.enabled: !comp.softwareRendering && comp.project.zoomStyle.motionBlur > 0
            && comp.zoom.velocity > 0.01
        layer.effect: MultiEffect {
            blurEnabled: true
            blurMax: 32
            blur: Math.min(1, comp.zoom.velocity * .32) * comp.project.zoomStyle.motionBlur
        }
        RoundedFrame {
            id: frame
            x: (composition.width - composition.videoWidth) / 2
            y: (composition.height - composition.videoHeight) / 2
            width: composition.videoWidth
            height: composition.videoHeight
            settings: comp.project.frame
            crop: comp.project.crop
            softwareRendering: comp.softwareRendering
            ref: composition.ref
            unframed: composition.noBackground
            nativePreview: composition.nativePreview
            zoomScale: comp.zoom.scale
            zoomCx: comp.zoom.cx
            zoomCy: comp.zoom.cy
            zoomOffsetX: comp.zoom.rigid && comp.zoom.scale > 1.001 ? composition.rigidOffsetX : 0
            zoomOffsetY: comp.zoom.rigid && comp.zoom.scale > 1.001 ? composition.rigidOffsetY : 0
        }
        Item {
            id: cursorViewport
            x: frame.x
            y: frame.y
            width: frame.width
            height: frame.height
            clip: true
            Item {
                id: cursorZoom
                width: cursorViewport.width
                height: cursorViewport.height
                transformOrigin: Item.TopLeft
                scale: comp.zoom.scale
                x: comp.zoom.cx * width * (1 - comp.zoom.scale)
                    + (comp.zoom.rigid && comp.zoom.scale > 1.001 ? composition.rigidOffsetX * width : 0)
                y: comp.zoom.cy * height * (1 - comp.zoom.scale)
                    + (comp.zoom.rigid && comp.zoom.scale > 1.001 ? composition.rigidOffsetY * height : 0)
                CursorOverlay {
                    id: cursorOverlay
                    anchors.fill: parent
                    cursor: comp.cursor
                    ripples: comp.ripples
                    settings: comp.project.cursor
                    colors: comp.project.renderTheme
                    ref: composition.cursorRef
                }
            }
        }
    }
    CameraOverlay {
        id: cameraOverlay
        visible: composition.cameraShown && !composition.mediaActive
            && (composition.cameraFull > 0 || comp.layout.bubble > 0)
        settings: comp.project.camera
        fullProgress: composition.cameraFull
        bubbleOpacity: comp.layout.bubble
        zoomScale: comp.zoom.scale
        outputWidth: composition.width
        outputHeight: composition.height
        sourceWidth: comp.cameraSourceWidth
        sourceHeight: comp.cameraSourceHeight
        softwareRendering: comp.softwareRendering
        nativePreview: composition.nativePreview
    }
    MediaLayer {
        id: mediaLayer
        anchors.fill: parent
        visible: composition.mediaActive
        // The preview holds the layer back until the clip's first frame, so the last frame of
        // an earlier clip never flashes.
        opacity: comp.media.ready ? 1 : 0
        media: comp.media
        frameSettings: comp.project.frame
        padding: composition.pad
        ref: composition.ref
        softwareRendering: comp.softwareRendering
        nativePreview: composition.nativePreview
    }
    KeystrokeOverlay {
        visible: comp.project.keystrokes.enabled && comp.keystrokePills.length > 0
            && !composition.screenCovered
        opacity: 1 - composition.cameraFull
        pills: comp.keystrokePills
        settings: comp.project.keystrokes
        colors: comp.project.renderTheme
        ref: composition.ref
    }
}
