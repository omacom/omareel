#pragma once

#include "YuvFrame.h"
#include <QByteArray>
#include <QImage>
#include <QObject>
#include <QString>
#include <QVariantList>
#include <QVariantMap>
#include <array>
#include <memory>

class QOffscreenSurface;
class QOpenGLBuffer;
class QOpenGLContext;
class QOpenGLExtraFunctions;
class QOpenGLFramebufferObject;
class QOpenGLShaderProgram;
class QOpenGLVertexArrayObject;
class QQmlComponent;
class QQmlEngine;
class QQuickItem;
class QQuickRenderControl;
class QQuickWindow;

namespace Reel {

// What Composition.qml reads as `comp` while exporting. The sizes and the project are set before
// Composition.qml loads and stay put (`setupChanged`, never emitted during the frame loop); the
// rest changes every frame (`changed`). One signal for both re-read the whole project map into
// JavaScript for every binding that touches it, every frame (about 1 ms a frame).
class CompositionState : public QObject
{
    Q_OBJECT
    Q_PROPERTY(int outputWidth MEMBER outputWidth NOTIFY setupChanged)
    Q_PROPERTY(int outputHeight MEMBER outputHeight NOTIFY setupChanged)
    Q_PROPERTY(int sourceWidth MEMBER sourceWidth NOTIFY setupChanged)
    Q_PROPERTY(int sourceHeight MEMBER sourceHeight NOTIFY setupChanged)
    Q_PROPERTY(double captureScale MEMBER captureScale NOTIFY setupChanged)
    Q_PROPERTY(bool cameraAvailable MEMBER cameraAvailable NOTIFY setupChanged)
    Q_PROPERTY(bool cameraVisible MEMBER cameraVisible NOTIFY changed)
    Q_PROPERTY(int cameraSourceWidth MEMBER cameraSourceWidth NOTIFY setupChanged)
    Q_PROPERTY(int cameraSourceHeight MEMBER cameraSourceHeight NOTIFY setupChanged)
    Q_PROPERTY(double time MEMBER time NOTIFY changed)
    Q_PROPERTY(QVariantMap project MEMBER project NOTIFY setupChanged)
    Q_PROPERTY(QVariantMap zoom MEMBER zoom NOTIFY changed)
    Q_PROPERTY(QVariantMap layout MEMBER layout NOTIFY changed)
    Q_PROPERTY(QVariantMap media MEMBER media NOTIFY changed)
    Q_PROPERTY(QVariantMap cursor MEMBER cursor NOTIFY changed)
    Q_PROPERTY(QVariantList ripples MEMBER ripples NOTIFY changed)
    Q_PROPERTY(QVariantList keystrokePills MEMBER keystrokePills NOTIFY changed)
    Q_PROPERTY(bool softwareRendering MEMBER softwareRendering CONSTANT)
public:
    using QObject::QObject;
    int outputWidth = 0;
    int outputHeight = 0;
    int sourceWidth = 0;
    int sourceHeight = 0;
    double captureScale = 1.0;   // physical pixels per logical pixel at capture time
    bool cameraAvailable = false;
    bool cameraVisible = true;
    int cameraSourceWidth = 0;
    int cameraSourceHeight = 0;
    double time = 0.0;
    QVariantMap project;
    QVariantMap zoom;
    QVariantMap layout;
    QVariantMap media;
    QVariantMap cursor;
    QVariantList ripples;
    QVariantList keystrokePills;
    bool softwareRendering = false;
    void notifyChanged() { emit changed(); }
signals:
    void changed();
    void setupChanged();
};

// Renders Composition.qml offscreen for the exporter, one frame at a time. With OpenGL it
// renders through QQuickRenderControl into a framebuffer and reads each frame back
// asynchronously, two frames late; on the software scene graph, which QQuickRenderControl
// does not support, it grabs a hidden window instead. Frames come back as tightly packed RGBA
// rows, bottom-up from OpenGL and top-down from the software path.
class ExportRenderer
{
public:
    // Time spent per stage across all frames, for --timing.
    struct Timing {
        qint64 uploadNs = 0;
        qint64 renderNs = 0;
        qint64 readbackNs = 0;
    };

    ExportRenderer();
    ~ExportRenderer();

    // What the composition shows. Fill it before init(), which loads Composition.qml against
    // it, and again before each frame.
    CompositionState &state() { return m_state; }
    // wantNv12 asks the OpenGL path to convert each rendered frame to NV12 on the GPU and read
    // that back instead of RGBA: 1.5 bytes a pixel instead of 4, and no RGBA-to-YUV pass in
    // ffmpeg. It falls back to RGBA when the context cannot render the two planes.
    bool init(int width, int height, bool softwareRendering, bool wantNv12, QString *error);
    // True after init() when frames come back as tightly packed top-down NV12 (Y, then
    // interleaved U/V at half size) rather than RGBA.
    bool outputsNv12() const { return m_nv12Output; }
    // Hands the composition the frame's pictures (a null image leaves that layer's as it was),
    // renders it, and returns in *pixels the frame that is ready: this one in software, the one
    // two frames back with OpenGL, or none yet.
    // The recording's next picture as YUV (instead of `screen` in renderFrame), for the GPU.
    void setScreenYuv(const YuvFrame &frame);
    bool renderFrame(const QImage &screen, const QImage &camera, const QImage &insert,
                     QByteArray *pixels, QString *error);
    // After the last frame: the frames still being read back, oldest first, one per call; false
    // once none is left or if a readback failed (leaving *error set).
    bool takePendingFrame(QByteArray *pixels, QString *error);
    // True when a read-back frame has no non-zero bytes (empty/transparent framebuffer).
    static bool isEmptyFrame(const QByteArray &pixels);
    // Frees the readback buffers once no frame is left to take.
    void releaseReadbacks();
    // Releases the scene graph's resources before a successful export tears the renderer down.
    void invalidate();
    // Runs the event loop once, then makes the export's OpenGL context current again.
    void processEvents();
    const Timing &timing() const { return m_timing; }

private:
    struct ReadbackSlot { unsigned int buffer = 0; int frame = -1; };
    bool initNv12();
    void convertToNv12();
    QByteArray mapReadback(ReadbackSlot &slot, QString *error);
    bool checkFirstFrame(const QByteArray &pixels, QString *error);

    int m_width = 0;
    int m_height = 0;
    bool m_softwareRendering = false;
    bool m_nv12Output = false;
    // Torn down in reverse: the composition, the QML engine, the state it reads, the window,
    // the render control, the framebuffer, the surface, and last the context.
    std::unique_ptr<QOpenGLContext> m_context;
    std::unique_ptr<QOffscreenSurface> m_surface;
    std::unique_ptr<QOpenGLFramebufferObject> m_fbo;
    // NV12 conversion targets: the full-size Y plane and the half-size interleaved U/V plane.
    std::unique_ptr<QOpenGLFramebufferObject> m_yFbo;
    std::unique_ptr<QOpenGLFramebufferObject> m_uvFbo;
    std::unique_ptr<QOpenGLShaderProgram> m_yProgram;
    std::unique_ptr<QOpenGLShaderProgram> m_uvProgram;
    std::unique_ptr<QOpenGLBuffer> m_quadBuffer;
    std::unique_ptr<QOpenGLVertexArrayObject> m_quadVao;
    std::unique_ptr<QQuickRenderControl> m_renderControl;
    std::unique_ptr<QQuickWindow> m_window;
    CompositionState m_state;
    std::unique_ptr<QQmlEngine> m_engine;
    std::unique_ptr<QQmlComponent> m_component;
    std::unique_ptr<QObject> m_rootObject;
    QQuickItem *m_frameSource = nullptr;
    QQuickItem *m_cameraFrameSource = nullptr;
    QQuickItem *m_mediaFrameSource = nullptr;
    // Four: mapping a readback waits for the GPU to finish that frame, which two in flight did
    // often enough to cost 2 ms a frame at 4K on the N1X.
    std::array<ReadbackSlot, 4> m_readbacks;
    qsizetype m_frameBytes = 0;
    QOpenGLExtraFunctions *m_glExtra = nullptr;
    int m_frame = 0;
    int m_pendingFrame = -1;
    bool m_checkedFirstFrame = false;
    Timing m_timing;
};

} // namespace Reel
