#include "ExportRenderer.h"

#include <QCoreApplication>
#include <QElapsedTimer>
#include <QOffscreenSurface>
#include <QOpenGLBuffer>
#include <QOpenGLContext>
#include <QOpenGLExtraFunctions>
#include <QOpenGLFramebufferObject>
#include <QOpenGLFunctions>
#include <QOpenGLShaderProgram>
#include <QOpenGLVertexArrayObject>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlEngine>
#include <QQuickGraphicsDevice>
#include <QQuickItem>
#include <QQuickRenderControl>
#include <QQuickRenderTarget>
#include <QQuickWindow>
#include <QVector2D>
#include <algorithm>
#include <cstring>

using namespace Reel;

namespace {

const char *const kQuadVertexShader = R"GLSL(
#version 120
attribute vec2 aPosition;
attribute vec2 aTexCoord;
varying vec2 vTexCoord;
void main()
{
    vTexCoord = aTexCoord;
    gl_Position = vec4(aPosition, 0.0, 1.0);
}
)GLSL";

const char *const kYuvYFragmentShader = R"GLSL(
#version 120
uniform sampler2D tex;
varying vec2 vTexCoord;
void main()
{
    // Read back flipped: row 0 in the readback buffer is the top of the image.
    vec3 rgb = texture2D(tex, vec2(vTexCoord.x, 1.0 - vTexCoord.y)).rgb;
    float y = 0.2126 * rgb.r + 0.7152 * rgb.g + 0.0722 * rgb.b;
    gl_FragColor = vec4(vec3(16.0 / 255.0 + y * (219.0 / 255.0)), 1.0);
}
)GLSL";

const char *const kYuvUvFragmentShader = R"GLSL(
#version 120
uniform sampler2D tex;
uniform vec2 texel;
varying vec2 vTexCoord;
void main()
{
    // Each destination texel covers a 2x2 block of the source: sample its four texel centres,
    // flipped vertically like the Y plane.
    vec2 uv = vec2(vTexCoord.x, 1.0 - vTexCoord.y);
    vec3 rgb = 0.25 * (
        texture2D(tex, uv + texel * vec2( 0.5,  0.5)).rgb +
        texture2D(tex, uv + texel * vec2(-0.5,  0.5)).rgb +
        texture2D(tex, uv + texel * vec2( 0.5, -0.5)).rgb +
        texture2D(tex, uv + texel * vec2(-0.5, -0.5)).rgb);
    float y = 0.2126 * rgb.r + 0.7152 * rgb.g + 0.0722 * rgb.b;
    float cb = (rgb.b - y) / 1.8556;
    float cr = (rgb.r - y) / 1.5748;
    gl_FragColor = vec4(128.0 / 255.0 + vec2(cb, cr) * (224.0 / 255.0), 0.0, 1.0);
}
)GLSL";

} // namespace

ExportRenderer::ExportRenderer() = default;
ExportRenderer::~ExportRenderer()
{
    // An export that failed before the frame loop still holds its readback buffers.
    if (!m_softwareRendering && m_glExtra && m_context && m_context->makeCurrent(m_surface.get()))
        releaseReadbacks();
}

bool ExportRenderer::initNv12()
{
    if (m_width <= 0 || m_height <= 0 || m_width % 2 != 0 || m_height % 2 != 0) {
        qWarning("reel: NV12 disabled: odd output size %dx%d", m_width, m_height);
        return false;
    }
    QOpenGLFramebufferObjectFormat yFormat;
    yFormat.setAttachment(QOpenGLFramebufferObject::NoAttachment);
    yFormat.setInternalTextureFormat(GL_R8);
    auto yFbo = std::make_unique<QOpenGLFramebufferObject>(m_width, m_height, yFormat);
    if (!yFbo->isValid()) { qWarning("reel: NV12 disabled: no Y framebuffer"); return false; }
    QOpenGLFramebufferObjectFormat uvFormat;
    uvFormat.setAttachment(QOpenGLFramebufferObject::NoAttachment);
    uvFormat.setInternalTextureFormat(GL_RG8);
    auto uvFbo = std::make_unique<QOpenGLFramebufferObject>(m_width / 2, m_height / 2, uvFormat);
    if (!uvFbo->isValid()) { qWarning("reel: NV12 disabled: no UV framebuffer"); return false; }

    const auto build = [](const char *fragment) -> std::unique_ptr<QOpenGLShaderProgram> {
        auto program = std::make_unique<QOpenGLShaderProgram>();
        if (!program->addShaderFromSourceCode(QOpenGLShader::Vertex, kQuadVertexShader)
            || !program->addShaderFromSourceCode(QOpenGLShader::Fragment, fragment)
            || !program->link()) {
            qWarning("reel: NV12 shader failed: %s", qPrintable(program->log()));
            return nullptr;
        }
        return program;
    };
    auto yProgram = build(kYuvYFragmentShader);
    auto uvProgram = build(kYuvUvFragmentShader);
    if (!yProgram || !uvProgram) return false;

    auto vao = std::make_unique<QOpenGLVertexArrayObject>();
    if (!vao->create()) { qWarning("reel: NV12 disabled: no vertex array"); return false; }
    vao->bind();
    auto buffer = std::make_unique<QOpenGLBuffer>(QOpenGLBuffer::VertexBuffer);
    if (!buffer->create() || !buffer->bind()) { qWarning("reel: NV12 disabled: no vertex buffer"); return false; }
    static const GLfloat quad[] = {
        -1.0f, -1.0f, 0.0f, 0.0f,
         1.0f, -1.0f, 1.0f, 0.0f,
        -1.0f,  1.0f, 0.0f, 1.0f,
         1.0f,  1.0f, 1.0f, 1.0f,
    };
    buffer->allocate(quad, sizeof(quad));
    const auto configure = [](QOpenGLShaderProgram &program) {
        program.bind();
        const int position = program.attributeLocation("aPosition");
        const int texCoord = program.attributeLocation("aTexCoord");
        program.enableAttributeArray(position);
        program.setAttributeBuffer(position, GL_FLOAT, 0, 2, 4 * sizeof(float));
        program.enableAttributeArray(texCoord);
        program.setAttributeBuffer(texCoord, GL_FLOAT, 2 * sizeof(float), 2, 4 * sizeof(float));
        program.release();
    };
    configure(*yProgram);
    configure(*uvProgram);
    buffer->release();
    vao->release();

    m_yFbo = std::move(yFbo);
    m_uvFbo = std::move(uvFbo);
    m_yProgram = std::move(yProgram);
    m_uvProgram = std::move(uvProgram);
    m_quadBuffer = std::move(buffer);
    m_quadVao = std::move(vao);
    m_glExtra->glActiveTexture(GL_TEXTURE0);
    m_glExtra->glBindTexture(GL_TEXTURE_2D, m_fbo->texture());
    m_glExtra->glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
    m_glExtra->glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
    m_glExtra->glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
    m_glExtra->glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
    m_glExtra->glBindTexture(GL_TEXTURE_2D, 0);
    m_glExtra->glPixelStorei(GL_PACK_ALIGNMENT, 1);
    return true;
}

void ExportRenderer::convertToNv12()
{
    m_glExtra->glDisable(GL_BLEND);
    m_glExtra->glDisable(GL_DEPTH_TEST);
    m_glExtra->glDisable(GL_CULL_FACE);
    m_glExtra->glDisable(GL_SCISSOR_TEST);
    m_glExtra->glDisable(GL_STENCIL_TEST);
    m_glExtra->glColorMask(GL_TRUE, GL_TRUE, GL_TRUE, GL_TRUE);
    m_glExtra->glActiveTexture(GL_TEXTURE0);
    m_glExtra->glBindTexture(GL_TEXTURE_2D, m_fbo->texture());
    m_quadVao->bind();
    const auto draw = [&](QOpenGLShaderProgram &program, QOpenGLFramebufferObject &target, bool uv) {
        target.bind();
        m_glExtra->glViewport(0, 0, target.width(), target.height());
        program.bind();
        program.setUniformValue("tex", 0);
        if (uv) program.setUniformValue("texel", QVector2D(1.0f / float(m_width), 1.0f / float(m_height)));
        m_glExtra->glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
        program.release();
    };
    draw(*m_yProgram, *m_yFbo, false);
    draw(*m_uvProgram, *m_uvFbo, true);
    m_quadVao->release();
}

bool ExportRenderer::init(int width, int height, bool softwareRendering, bool wantNv12, QString *error)
{
    m_width = width;
    m_height = height;
    m_softwareRendering = softwareRendering;
    if (!softwareRendering) {
        m_context = std::make_unique<QOpenGLContext>();
        if (!m_context->create()) { if (error) *error = QStringLiteral("Could not create OpenGL context"); return false; }
        m_surface = std::make_unique<QOffscreenSurface>();
        m_surface->setFormat(m_context->format());
        m_surface->create();
        if (!m_surface->isValid() || !m_context->makeCurrent(m_surface.get())) {
            if (error) *error = QStringLiteral("Could not create an offscreen OpenGL surface");
            return false;
        }
        m_glExtra = m_context->extraFunctions();
        m_glExtra->initializeOpenGLFunctions();
        QOpenGLFramebufferObjectFormat fboFormat;
        fboFormat.setAttachment(QOpenGLFramebufferObject::CombinedDepthStencil);
        m_fbo = std::make_unique<QOpenGLFramebufferObject>(width, height, fboFormat);
        if (!m_fbo->isValid()) { if (error) *error = QStringLiteral("Could not create render framebuffer"); return false; }
        if (wantNv12 && initNv12()) m_nv12Output = true;
    }
    if (softwareRendering) {
        // Qt's software scene-graph adaptation rejects QQuickRenderControl. A hidden
        // offscreen QQuickWindow keeps headless export functional on hosts with no EGL/GL.
        m_window = std::make_unique<QQuickWindow>();
    } else {
        m_renderControl = std::make_unique<QQuickRenderControl>();
        m_window = std::make_unique<QQuickWindow>(m_renderControl.get());
        m_window->setGraphicsDevice(QQuickGraphicsDevice::fromOpenGLContext(m_context.get()));
        QQuickRenderTarget target = QQuickRenderTarget::fromOpenGLTexture(m_fbo->texture(), {width, height});
        m_window->setRenderTarget(target);
    }
    m_window->setGeometry(0, 0, width, height);
    m_window->setColor(Qt::transparent);
    if (!softwareRendering && !m_renderControl->initialize()) {
        if (error) *error = QStringLiteral("Could not initialize Qt Quick render control");
        return false;
    }

    m_engine = std::make_unique<QQmlEngine>();
    m_engine->rootContext()->setContextProperty(QStringLiteral("comp"), &m_state);
    m_component = std::make_unique<QQmlComponent>(
        m_engine.get(), QUrl(QStringLiteral("qrc:/qt/qml/Reel/Composition.qml")));
    if (m_component->status() != QQmlComponent::Ready) {
        if (error) *error = m_component->errorString();
        return false;
    }
    m_rootObject.reset(m_component->create());
    auto *rootItem = qobject_cast<QQuickItem *>(m_rootObject.get());
    if (!rootItem) { if (error) *error = QStringLiteral("Composition.qml did not create a QQuickItem"); return false; }
    rootItem->setParentItem(m_window->contentItem());
    rootItem->setSize(QSizeF(width, height));
    // Each picture goes to a FrameSource, found by the name Composition.qml gives it.
    m_frameSource = rootItem->findChild<QQuickItem *>(QStringLiteral("videoFrameSource"));
    if (!m_frameSource) { if (error) *error = QStringLiteral("Composition has no FrameSource"); return false; }
    m_cameraFrameSource = rootItem->findChild<QQuickItem *>(QStringLiteral("cameraFrameSource"));
    if (!m_cameraFrameSource) { if (error) *error = QStringLiteral("Composition has no camera FrameSource"); return false; }
    m_mediaFrameSource = rootItem->findChild<QQuickItem *>(QStringLiteral("mediaFrameSource"));
    if (!m_mediaFrameSource) { if (error) *error = QStringLiteral("Composition has no inserted-clip FrameSource"); return false; }
    // Pictures reach the sources through FrameSource::setImage by name, so make sure it is there.
    if (m_frameSource->metaObject()->indexOfMethod("setImage(QImage)") < 0) {
        if (error) *error = QStringLiteral("Composition has no FrameSource");
        return false;
    }

    m_frameBytes = m_nv12Output ? qsizetype(width) * height * 3 / 2 : qsizetype(width) * height * 4;
    if (!softwareRendering) {
        for (auto &slot : m_readbacks) {
            m_glExtra->glGenBuffers(1, &slot.buffer);
            m_glExtra->glBindBuffer(GL_PIXEL_PACK_BUFFER, slot.buffer);
            m_glExtra->glBufferData(GL_PIXEL_PACK_BUFFER, m_frameBytes, nullptr, GL_STREAM_READ);
        }
        m_glExtra->glBindBuffer(GL_PIXEL_PACK_BUFFER, 0);
    }
    return true;
}

void ExportRenderer::processEvents()
{
    QCoreApplication::processEvents();
    // Painting the editor while a queue is full can switch GL contexts.
    // Restore ours before touching its readbacks or framebuffer again.
    if (m_context) m_context->makeCurrent(m_surface.get());
}

QByteArray ExportRenderer::mapReadback(ReadbackSlot &slot, QString *error)
{
    QByteArray bytes(m_frameBytes, Qt::Uninitialized);
    m_glExtra->glBindBuffer(GL_PIXEL_PACK_BUFFER, slot.buffer);
    const void *mapped = m_glExtra->glMapBufferRange(GL_PIXEL_PACK_BUFFER, 0, m_frameBytes,
                                                     GL_MAP_READ_BIT);
    if (!mapped) {
        if (error) *error = QStringLiteral("Could not map asynchronous frame readback");
        return QByteArray();
    }
    std::memcpy(bytes.data(), mapped, m_frameBytes);
    m_glExtra->glUnmapBuffer(GL_PIXEL_PACK_BUFFER);
    slot.frame = -1;
    return bytes;
}

bool ExportRenderer::isEmptyFrame(const QByteArray &pixels)
{
    return std::all_of(pixels.cbegin(), pixels.cend(), [](char byte) { return byte == 0; });
}

bool ExportRenderer::checkFirstFrame(const QByteArray &pixels, QString *error)
{
    if (m_checkedFirstFrame) return true;
    m_checkedFirstFrame = true;
    if (!isEmptyFrame(pixels)) return true;
    if (error) {
        *error = m_softwareRendering
            ? QStringLiteral("Rendered frame was empty")
            : QStringLiteral("Rendered frame was empty (GPU framebuffer readback produced no pixels)");
    }
    return false;
}

void ExportRenderer::setScreenYuv(const YuvFrame &frame)
{
    QMetaObject::invokeMethod(m_frameSource, "setYuvFrame", Qt::DirectConnection, Q_ARG(Reel::YuvFrame, frame));
}

bool ExportRenderer::renderFrame(const QImage &screen, const QImage &camera, const QImage &insert,
                                 QByteArray *pixels, QString *error)
{
    pixels->clear();
    const int frame = m_frame++;
    m_state.notifyChanged();
    QElapsedTimer stageTimer;
    stageTimer.start();
    // FrameSource::setImage, called through the meta-object.
    const auto upload = [](QQuickItem *source, const QImage &image) {
        QMetaObject::invokeMethod(source, "setImage", Qt::DirectConnection, Q_ARG(QImage, image));
    };
    if (!insert.isNull()) upload(m_mediaFrameSource, insert);
    if (!screen.isNull()) upload(m_frameSource, screen);
    if (!camera.isNull()) upload(m_cameraFrameSource, camera);
    processEvents();
    m_timing.uploadNs += stageTimer.nsecsElapsed();
    if (m_softwareRendering) {
        m_window->show();
        m_window->requestUpdate();
        QCoreApplication::processEvents();
        QImage rendered = m_window->grabWindow();
        rendered = rendered.convertToFormat(QImage::Format_RGBA8888);
        if (rendered.size() != QSize(m_width, m_height)) {
            if (error) *error = QStringLiteral("Could not grab the rendered frame");
            return false;
        }
        *pixels = QByteArray(reinterpret_cast<const char *>(rendered.constBits()),
                             rendered.sizeInBytes());
        if (!checkFirstFrame(*pixels, error)) {
            pixels->clear();
            return false;
        }
        return true;
    }
    m_fbo->bind();
    m_context->functions()->glViewport(0, 0, m_width, m_height);
    m_context->functions()->glClearColor(0, 0, 0, 0);
    m_context->functions()->glClear(GL_COLOR_BUFFER_BIT | GL_DEPTH_BUFFER_BIT | GL_STENCIL_BUFFER_BIT);
    stageTimer.restart();
    m_renderControl->beginFrame();
    m_renderControl->polishItems();
    m_timing.renderNs += stageTimer.nsecsElapsed();
    stageTimer.restart();
    m_renderControl->sync();
    m_timing.uploadNs += stageTimer.nsecsElapsed();
    stageTimer.restart();
    m_renderControl->render();
    m_renderControl->endFrame();
    if (m_nv12Output) {
        convertToNv12();
    }
    m_timing.renderNs += stageTimer.nsecsElapsed();
    stageTimer.restart();
    // This frame's readback starts as the one m_readbacks.size() frames back is collected.
    auto &slot = m_readbacks[frame % int(m_readbacks.size())];
    if (slot.frame >= 0) {
        QString mapError;
        *pixels = mapReadback(slot, &mapError);
        if (mapError.isEmpty() && !checkFirstFrame(*pixels, &mapError)) pixels->clear();
        if (!mapError.isEmpty()) {
            if (error) *error = mapError;
            return false;
        }
    }
    // Qt may leave another framebuffer bound after endFrame(); read from ours.
    m_glExtra->glBindBuffer(GL_PIXEL_PACK_BUFFER, slot.buffer);
    if (m_nv12Output) {
        if (!m_yFbo->bind()) {
            if (error) *error = QStringLiteral("Could not bind Y framebuffer for readback");
            return false;
        }
        m_glExtra->glReadPixels(0, 0, m_width, m_height, GL_RED, GL_UNSIGNED_BYTE, nullptr);
        if (!m_uvFbo->bind()) {
            if (error) *error = QStringLiteral("Could not bind UV framebuffer for readback");
            return false;
        }
        const quintptr uvOffset = static_cast<quintptr>(qsizetype(m_width) * m_height);
        m_glExtra->glReadPixels(0, 0, m_width / 2, m_height / 2, GL_RG, GL_UNSIGNED_BYTE,
                                reinterpret_cast<void *>(uvOffset));
    } else {
        if (!m_fbo->bind()) {
            if (error) *error = QStringLiteral("Could not bind render framebuffer for readback");
            return false;
        }
        m_glExtra->glReadPixels(0, 0, m_width, m_height, GL_RGBA, GL_UNSIGNED_BYTE, nullptr);
    }
    slot.frame = frame;
    m_glExtra->glBindBuffer(GL_PIXEL_PACK_BUFFER, 0);
    m_timing.readbackNs += stageTimer.nsecsElapsed();
    return true;
}

bool ExportRenderer::takePendingFrame(QByteArray *pixels, QString *error)
{
    if (m_softwareRendering) return false;
    if (m_pendingFrame < 0) m_pendingFrame = std::max(0, m_frame - int(m_readbacks.size()));
    while (m_pendingFrame < m_frame) {
        const int frame = m_pendingFrame++;
        auto &slot = m_readbacks[frame % int(m_readbacks.size())];
        if (slot.frame != frame) continue;
        QString readError;
        *pixels = mapReadback(slot, &readError);
        if (readError.isEmpty() && !checkFirstFrame(*pixels, &readError)) pixels->clear();
        if (!readError.isEmpty()) {
            if (error) *error = readError;
            return false;
        }
        return true;
    }
    return false;
}

void ExportRenderer::releaseReadbacks()
{
    if (m_softwareRendering) return;
    m_glExtra->glBindBuffer(GL_PIXEL_PACK_BUFFER, 0);
    for (auto &slot : m_readbacks) {
        if (slot.buffer) m_glExtra->glDeleteBuffers(1, &slot.buffer);
        slot.buffer = 0;
    }
}

void ExportRenderer::invalidate()
{
    if (m_renderControl) m_renderControl->invalidate();
}
