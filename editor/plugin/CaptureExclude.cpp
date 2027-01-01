#include <hyprland/src/plugins/PluginAPI.hpp>
#include <hyprland/src/render/OpenGL.hpp>
#include <hyprland/src/render/Renderer.hpp>
#include <hyprland/src/render/pass/TexPassElement.hpp>
// CMake sets REEL_HYPRLAND_MINOR from the headers' version.h. 0.56 is built only while
// Omarchy's stable channel runs it; each #if below goes with it.
#if REEL_HYPRLAND_MINOR >= 57
#include <hyprland/src/render/Context.hpp>
#endif
#include <hyprland/src/desktop/view/LayerSurface.hpp>
#include <hyprland/src/desktop/view/Popup.hpp>
#include <hyprland/src/desktop/view/WLSurface.hpp>
#include <hyprland/src/output/Monitor.hpp>
#include <hyprland/src/state/MonitorState.hpp>
#include <hyprland/src/protocols/LayerShell.hpp>
#include <hyprland/src/protocols/core/Compositor.hpp>
#include <hyprland/src/managers/SessionLockManager.hpp>
#include <hyprland/src/pointer/PointerManager.hpp>
#if REEL_HYPRLAND_MINOR >= 57
#include <hyprland/src/desktop/view/window/Window.hpp>
#include <hyprland/src/managers/screenshare/ScreenshareManager.hpp>
#endif
#include <algorithm>
#include <cstdio>
#include <dlfcn.h>
#include <sstream>
#include <stdexcept>
#include <unistd.h>
#include <hyprutils/utils/ScopeGuard.hpp>
#if defined(__aarch64__)
#include "Arm64Hook.hpp"
#endif

namespace {
constexpr auto VERSION = "0.2.0";
// 0.57 copies the unzoomed scene into the capture mirror and hooks software
// cursor rendering, keeping the pointer out of capture buffers. The 0.56 build
// keeps the zoom baked into screen.mp4 and cannot exclude cursors.
#if REEL_HYPRLAND_MINOR >= 57
constexpr bool UNZOOMED_CAPTURE = true;
constexpr bool CURSOR_EXCLUSION = true;
#else
constexpr bool UNZOOMED_CAPTURE = false;
constexpr bool CURSOR_EXCLUSION = false;
#endif
HANDLE handle = nullptr;

// Hyprland's function hooks only patch x86-64 code, so aarch64 uses the plugin's own.
class RenderHook {
  public:
    bool install(void* source, void* destination) {
#if defined(__aarch64__)
        return m_hook.install(source, destination);
#else
        m_hook = HyprlandAPI::createFunctionHook(handle, source, destination);
        return m_hook && m_hook->hook();
#endif
    }
    void remove() {
#if defined(__aarch64__)
        m_hook.remove();
#else
        if (m_hook)
            m_hook->unhook();
        m_hook = nullptr;
#endif
    }
    void* original() const {
#if defined(__aarch64__)
        return m_hook.original();
#else
        return m_hook->m_original;
#endif
    }
    std::string error() const {
#if defined(__aarch64__)
        return m_hook.error();
#else
        return "Hyprland could not hook it";
#endif
    }

  private:
#if defined(__aarch64__)
    Arm64Hook m_hook;
#else
    CFunctionHook* m_hook = nullptr;
#endif
};
RenderHook layerHook;
RenderHook mirrorHook;
RenderHook cursorHook;
std::vector<std::string> prefixes{"reel-"};
// Hyprland's cursor status also turns false for its own hide conditions
// (hide_on_key_press, inactive_timeout, hide_on_touch/tablet). The editor has
// its own Hide when idle setting, so the recorder needs to know instead whether
// there is a client cursor surface and it is not hidden by cursor:invisible or
// input capture. Typed member pointers keep this narrowly scoped access checked
// by the compiler; no hard-coded offsets or global redefinition of private are
// used.
struct CursorHiddenByConditionMember {
    using Type = bool Render::IHyprRenderer::*;
    friend Type cursorHiddenByConditionMember(CursorHiddenByConditionMember);
};
template <typename Tag, typename Tag::Type Member> struct CursorHiddenMemberAccess {
    friend typename Tag::Type cursorHiddenByConditionMember(Tag) { return Member; }
};
template struct CursorHiddenMemberAccess<CursorHiddenByConditionMember, &Render::IHyprRenderer::m_cursorHiddenByCondition>;

struct CursorHasSurfaceMember {
    using Type = bool Render::IHyprRenderer::*;
    friend Type cursorHasSurfaceMember(CursorHasSurfaceMember);
};
template <typename Tag, typename Tag::Type Member> struct CursorSurfaceMemberAccess {
    friend typename Tag::Type cursorHasSurfaceMember(Tag) { return Member; }
};
template struct CursorSurfaceMemberAccess<CursorHasSurfaceMember, &Render::IHyprRenderer::m_cursorHasSurface>;
#if REEL_HYPRLAND_MINOR >= 57
struct CaptureSessionsMember {
    using Type = std::vector<WP<Screenshare::CScreenshareSession>> Screenshare::CScreenshareManager::*;
    friend Type captureSessionsMember(CaptureSessionsMember);
};
template <typename Tag, typename Tag::Type Member> struct CaptureSessionsMemberAccess {
    friend typename Tag::Type captureSessionsMember(Tag) { return Member; }
};
template struct CaptureSessionsMemberAccess<CaptureSessionsMember, &Screenshare::CScreenshareManager::m_sessions>;

struct CaptureTypeMember {
    using Type = Screenshare::eScreenshareType Screenshare::CScreenshareSession::*;
    friend Type captureTypeMember(CaptureTypeMember);
};
template <typename Tag, typename Tag::Type Member> struct CaptureTypeMemberAccess {
    friend typename Tag::Type captureTypeMember(Tag) { return Member; }
};
template struct CaptureTypeMemberAccess<CaptureTypeMember, &Screenshare::CScreenshareSession::m_type>;

struct CaptureWindowMember {
    using Type = PHLWINDOWREF Screenshare::CScreenshareSession::*;
    friend Type captureWindowMember(CaptureWindowMember);
};
template <typename Tag, typename Tag::Type Member> struct CaptureWindowMemberAccess {
    friend typename Tag::Type captureWindowMember(Tag) { return Member; }
};
template struct CaptureWindowMemberAccess<CaptureWindowMember, &Screenshare::CScreenshareSession::m_window>;

struct CaptureBoxMember {
    using Type = CBox Screenshare::CScreenshareSession::*;
    friend Type captureBoxMember(CaptureBoxMember);
};
template <typename Tag, typename Tag::Type Member> struct CaptureBoxMemberAccess {
    friend typename Tag::Type captureBoxMember(Tag) { return Member; }
};
template struct CaptureBoxMemberAccess<CaptureBoxMember, &Screenshare::CScreenshareSession::m_captureBox>;

SP<IPC::Socket1::SCommand> command;
using LayerFn = void (*)(Render::IHyprRenderer*, Render::CRenderContext&, PHLLS, PHLMONITOR, const Time::steady_tp&, bool, bool, bool);
using MirrorFn = bool (*)(Render::GL::CHyprOpenGLImpl*, Render::CRenderContext&, const CBox&);
using CursorFn = void (*)(Pointer::CPointerManager*, Render::CRenderContext&, PHLMONITOR, const Time::steady_tp&, CRegion&,
                          std::optional<Vector2D>, bool, bool);
#else
SP<SHyprCtlCommand> command;
using LayerFn = void (*)(Render::IHyprRenderer*, PHLLS, PHLMONITOR, const Time::steady_tp&, bool, bool);
using MirrorFn = bool (*)(Render::GL::CHyprOpenGLImpl*, const CBox&);

// end() enables the final-output shader before the mirror hook. Surface textures can
// have no image description, and OpenGL.cpp:1523 dereferences it in that mode.
// A typed member pointer keeps this narrowly scoped access checked by the compiler;
// no hard-coded offsets or global redefinition of private are used.
struct FinalShaderMember {
    using Type = bool Render::GL::CHyprOpenGLImpl::*;
    friend Type finalShaderMember(FinalShaderMember);
};
template <typename Tag, typename Tag::Type Member> struct MemberAccess {
    friend typename Tag::Type finalShaderMember(Tag) { return Member; }
};
template struct MemberAccess<FinalShaderMember, &Render::GL::CHyprOpenGLImpl::m_applyFinalShader>;
#endif

bool matches(const PHLLS& layer) {
    return layer && std::ranges::any_of(prefixes, [&](const auto& prefix) { return layer->m_namespace.starts_with(prefix); });
}

#if REEL_HYPRLAND_MINOR >= 57
// What renderLayer draws on a monitor: mapped, not fading out, not fully transparent.
bool shown(const PHLLS& layer) {
    return layer->mapped() && layer->acceptsInput() && layer->alphaNonZero();
}

void renderSoftwareCursors(Pointer::CPointerManager* mgr, Render::CRenderContext& ctx, PHLMONITOR monitor,
                           const Time::steady_tp& when, CRegion& damage, std::optional<Vector2D> position,
                           bool screencopy, bool force) {
    // Capture buffers must not contain the compositor's software pointer. The
    // mirror hook redraws it after the capture copy, so the display still sees
    // it while the recorder does not.
    if (!screencopy && monitor && monitor->needsACopyFB()) {
        // The original would have advanced an animated cursor surface here.
        const auto& image = mgr->currentCursorImage();
        if (image.surface && !ctx.m_blockSurfaceFeedback)
            image.surface->resource()->frame(when);
        return;
    }
    reinterpret_cast<CursorFn>(cursorHook.original())(mgr, ctx, monitor, when, damage, position, screencopy, force);
}

void drawSoftwareCursor(Render::CRenderContext& ctx, PHLMONITOR monitor) {
    const auto mgr = Pointer::mgr().get();
    if (!mgr || !monitor || monitor->isMirror())
        return;
    // Only redraw when the compositor is using the software cursor and it should
    // be visible. At 1x the hardware cursor plane already shows it.
    if (!mgr->softwareLockedFor(monitor) || !g_pHyprRenderer->shouldRenderCursor())
        return;
    const auto texture = mgr->getCurrentCursorTexture();
    if (!texture)
        return;
    CBox box = mgr->getCursorBoxGlobal();
    box.translate(-monitor->m_position);
    if (box.intersection(CBox{{}, {monitor->m_size}}).empty())
        return;
    box.scale(monitor->m_scale);
    box.x = std::round(box.x);
    box.y = std::round(box.y);
    // The pass list has already been rendered by the time the mirror is saved,
    // so a pass element would never reach the display. Draw it immediately into
    // the display buffer, after the mirror copy, so the recording stays clean.
    CTexPassElement::SRenderData data;
    data.tex = texture;
    data.box = box.round();
    CRegion full{0, 0, monitor->m_transformedSize.x, monitor->m_transformedSize.y};
    g_pHyprRenderer->draw(ctx, data, full);
}

void renderLayer(Render::IHyprRenderer* renderer, Render::CRenderContext& ctx, PHLLS layer, PHLMONITOR monitor,
                 const Time::steady_tp& when, bool popups, bool lockscreen, bool workspaceScene) {
    // Snapshots on a captured monitor omit these layers too, as do workspace captures.
    if (matches(layer) && (ctx.m_renderingCapture || (monitor && monitor->needsACopyFB())))
        return;
    reinterpret_cast<LayerFn>(layerHook.original())(renderer, ctx, layer, monitor, when, popups, lockscreen, workspaceScene);
}

void drawLayer(Render::CRenderContext& ctx, const PHLLS& layer, const PHLMONITOR& monitor, bool popups) {
    if (!matches(layer) || !shown(layer) || !layer->wlSurface() || !layer->wlSurface()->resource())
        return;
    // Never paint an ordinary layer over the session lock.
    if (g_pSessionLockManager->isSessionLocked() && !layer->m_ruleApplicator->aboveLock().valueOrDefault())
        return;
    const auto size = layer->size(Desktop::View::IGeometric::GEOMETRIC_CURRENT);
    CSurfacePassElement::SRenderData data{monitor, Time::steadyNow(), layer->position(Desktop::View::IGeometric::GEOMETRIC_CURRENT)};
    data.fadeAlpha = layer->alpha()[Desktop::View::LS_ALPHA_FADE]->value();
    data.surface = layer->wlSurface()->resource();
    data.w = size.x;
    data.h = size.y;
    data.pLS = layer;
    data.decorate = false;
    data.blur = false;
    data.clipBox = CBox{0, 0, monitor->m_size.x, monitor->m_size.y}.scale(monitor->m_scale).round();
    const auto draw = [&](SP<CWLSurfaceResource> surface, const Vector2D& offset, bool main) {
        if (!surface || !surface->m_current.texture || surface->m_current.size.x < 1 || surface->m_current.size.y < 1)
            return;
        data.localPos = offset;
        data.texture = surface->m_current.texture;
        data.surface = surface;
        data.mainSurface = main;
        g_pHyprRenderer->draw(ctx, data, ctx.m_data.damage);
        ++data.surfaceCounter;
    };
    if (!popups) {
        layer->wlSurface()->resource()->breadthfirst([&](SP<CWLSurfaceResource> surface, const Vector2D& offset, void*) {
            draw(surface, offset, surface == layer->wlSurface()->resource());
        }, nullptr);
    } else if (layer->popupHead()) {
        data.squishOversized = false;
        data.dontRound = true;
        data.popup = true;
        data.discardMode &= ~DISCARD_ALPHA;
        layer->popupHead()->breadthfirst([&](WP<Desktop::View::CPopup> popup, void*) {
            if (popup && popup->mapped() && popup->resource() && popup->alphaNonZero() && popup->acceptsInput())
                draw(popup->wlSurface()->resource(), popup->coordsRelativeToParent(), false);
        }, nullptr);
    }
}

bool saveMirror(Render::GL::CHyprOpenGLImpl* gl, Render::CRenderContext& ctx, const CBox& box) {
    const auto monitor = ctx.m_data.pMonitor.lock();
    // The capture source stays at 1x so the editor can apply and edit the live
    // zoom. The display keeps it: end() still uses the caller's zoomed box for
    // the final blit after this hook.
    CBox mirrorBox = box;
    if (monitor && ctx.m_data.mouseZoomFactor != 1.F)
        mirrorBox = CBox{0, 0, monitor->m_transformedSize.x, monitor->m_transformedSize.y};
    const bool result = reinterpret_cast<MirrorFn>(mirrorHook.original())(gl, ctx, mirrorBox);
    if (!monitor)
        return result;
    // bind() only binds the framebuffer and viewport; draw-buffer state belongs to the FB.
    GLint count = 0;
    glGetIntegerv(GL_MAX_DRAW_BUFFERS, &count);
    std::vector<GLenum> buffers(count);
    for (int index = 0; index < count; ++index) {
        GLint buffer = GL_NONE;
        glGetIntegerv(GL_DRAW_BUFFER0 + index, &buffer);
        buffers[index] = buffer;
    }
    const GLenum displayOnly = GL_COLOR_ATTACHMENT0;
    glDrawBuffers(1, &displayOnly);
    // end() enables the final-output shader only after the mirror copy, but never let a surface
    // texture without an image description reach it.
    const bool savedFinalShader = ctx.m_gl.applyFinalShader;
    // Surface drawing changes the clip box, UVs and filtering; the scope puts them back.
    const auto drawState = ctx.saveDrawState();
    ctx.m_gl.applyFinalShader = false;
    Hyprutils::Utils::CScopeGuard restore([&] {
        ctx.m_gl.applyFinalShader = savedFinalShader;
        glDrawBuffers(count, buffers.data());
    });
    for (const auto plane : {ZWLR_LAYER_SHELL_V1_LAYER_TOP, ZWLR_LAYER_SHELL_V1_LAYER_OVERLAY})
        for (const auto& weak : monitor->m_layerSurfaceLayers[plane])
            drawLayer(ctx, weak.lock(), monitor, false);
    for (const auto& plane : monitor->m_layerSurfaceLayers)
        for (const auto& weak : plane)
            drawLayer(ctx, weak.lock(), monitor, true);
    drawSoftwareCursor(ctx, monitor);
    return result;
}
#else
// What renderLayer draws on a monitor.
bool shown(const PHLLS& layer) {
    return layer->visible();
}

void renderLayer(Render::IHyprRenderer* renderer, PHLLS layer, PHLMONITOR monitor,
                 const Time::steady_tp& when, bool popups, bool lockscreen) {
    // m_fakeFrame is private in 0.56.2; snapshots on a captured monitor omit these layers too.
    if (matches(layer) && monitor && monitor->needsACopyFB())
        return;
    reinterpret_cast<LayerFn>(layerHook.original())(renderer, layer, monitor, when, popups, lockscreen);
}

void drawLayer(const PHLLS& layer, const PHLMONITOR& monitor, bool popups) {
    if (!matches(layer) || !layer->visible() || !layer->wlSurface() || !layer->wlSurface()->resource())
        return;
    // Never paint an ordinary layer over the session lock.
    if (g_pSessionLockManager->isSessionLocked() && !layer->m_ruleApplicator->aboveLock().valueOrDefault())
        return;
    const auto size = layer->size(Desktop::View::IGeometric::GEOMETRIC_CURRENT);
    CSurfacePassElement::SRenderData data{monitor, Time::steadyNow(), layer->position(Desktop::View::IGeometric::GEOMETRIC_CURRENT)};
    data.fadeAlpha = layer->alpha()[Desktop::View::LS_ALPHA_FADE]->value();
    data.surface = layer->wlSurface()->resource();
    data.w = size.x;
    data.h = size.y;
    data.pLS = layer;
    data.decorate = false;
    data.blur = false;
    data.clipBox = CBox{0, 0, monitor->m_size.x, monitor->m_size.y}.scale(monitor->m_scale).round();
    const auto draw = [&](SP<CWLSurfaceResource> surface, const Vector2D& offset, bool main) {
        if (!layer->visible() || !surface || !surface->m_current.texture || surface->m_current.size.x < 1 || surface->m_current.size.y < 1)
            return;
        data.localPos = offset;
        data.texture = surface->m_current.texture;
        data.surface = surface;
        data.mainSurface = main;
        g_pHyprRenderer->draw(data, g_pHyprRenderer->m_renderData.damage);
        ++data.surfaceCounter;
    };
    if (!popups) {
        layer->wlSurface()->resource()->breadthfirst([&](SP<CWLSurfaceResource> surface, const Vector2D& offset, void*) {
            draw(surface, offset, surface == layer->wlSurface()->resource());
        }, nullptr);
    } else if (layer->m_popupHead) {
        data.squishOversized = false;
        data.dontRound = true;
        data.popup = true;
        data.discardMode &= ~DISCARD_ALPHA;
        layer->m_popupHead->breadthfirst([&](WP<Desktop::View::CPopup> popup, void*) {
            if (popup && popup->aliveAndVisible())
                draw(popup->wlSurface()->resource(), popup->coordsRelativeToParent(), false);
        }, nullptr);
    }
}

bool saveMirror(Render::GL::CHyprOpenGLImpl* gl, const CBox& box) {
    const bool result = reinterpret_cast<MirrorFn>(mirrorHook.original())(gl, box);
    const auto monitor = g_pHyprRenderer->m_renderData.pMonitor.lock();
    if (!monitor)
        return result;
    // bind() only binds the framebuffer and viewport; draw-buffer state belongs to the FB.
    GLint count = 0;
    glGetIntegerv(GL_MAX_DRAW_BUFFERS, &count);
    std::vector<GLenum> buffers(count);
    for (int index = 0; index < count; ++index) {
        GLint buffer = GL_NONE;
        glGetIntegerv(GL_DRAW_BUFFER0 + index, &buffer);
        buffers[index] = buffer;
    }
    const GLenum displayOnly = GL_COLOR_ATTACHMENT0;
    glDrawBuffers(1, &displayOnly);
    auto& finalShader = gl->*finalShaderMember(FinalShaderMember{});
    const bool savedFinalShader = finalShader;
    auto& renderData = g_pHyprRenderer->m_renderData;
    const auto savedClip = renderData.clipBox;
    const auto savedNearest = renderData.useNearestNeighbor;
    const auto savedUVTop = renderData.primarySurfaceUVTopLeft;
    const auto savedUVBottom = renderData.primarySurfaceUVBottomRight;
    finalShader = false;
    // end() has enabled monitor transforms for its final blit; surface drawing uses the scene state.
    g_pHyprRenderer->pushMonitorTransformEnabled(false);
    Hyprutils::Utils::CScopeGuard restore([&] {
        g_pHyprRenderer->popMonitorTransformEnabled();
        finalShader = savedFinalShader;
        renderData.clipBox = savedClip;
        renderData.useNearestNeighbor = savedNearest;
        renderData.primarySurfaceUVTopLeft = savedUVTop;
        renderData.primarySurfaceUVBottomRight = savedUVBottom;
        glDrawBuffers(count, buffers.data());
    });
    for (const auto plane : {ZWLR_LAYER_SHELL_V1_LAYER_TOP, ZWLR_LAYER_SHELL_V1_LAYER_OVERLAY})
        for (const auto& weak : monitor->m_layerSurfaceLayers[plane])
            drawLayer(weak.lock(), monitor, false);
    for (const auto& plane : monitor->m_layerSurfaceLayers)
        for (const auto& weak : plane)
            drawLayer(weak.lock(), monitor, true);
    return result;
}
#endif

std::string quote(const std::string& text) {
    std::string result = "\"";
    constexpr char hex[] = "0123456789abcdef";
    for (unsigned char c : text) {
        if (c == '\\' || c == '"') { result += '\\'; result += c; }
        else if (c < 32) { result += "\\u00"; result += hex[c >> 4]; result += hex[c & 15]; }
        else result += c;
    }
    return result + "\"";
}

std::string captureStatus() {
#if REEL_HYPRLAND_MINOR >= 57
    // The desktop portal selects its source after the encoder launches, so
    // read the active compositor screenshare sessions back for the recorder.
    auto number = [](double value) { return std::format("{:.4f}", value); };
    std::string result = "{\"version\":1,\"sessions\":[";
    bool first = true;
    auto& manager = Screenshare::mgr();
    if (manager) {
        const auto& sessions = manager.get()->*captureSessionsMember(CaptureSessionsMember{});
        for (const auto& weak : sessions) {
            const auto session = weak.lock();
            if (!session || !session->isActive())
                continue;
            const auto type = session.get()->*captureTypeMember(CaptureTypeMember{});
            const auto monitor = session->monitor();
            if (!monitor)
                continue;
            const double scale = monitor->m_scale > 0 ? monitor->m_scale : 1.0;
            std::string kind;
            double x = 0, y = 0, width = 0, height = 0;
            if (type == Screenshare::SHARE_WINDOW) {
                const auto window = (session.get()->*captureWindowMember(CaptureWindowMember{})).lock();
                if (!window)
                    continue;
                const auto box = window->geometricBox(Desktop::View::IGeometric::GEOMETRIC_CURRENT);
                if (box.w <= 0 || box.h <= 0)
                    continue;
                kind = "window";
                x = box.x;
                y = box.y;
                const auto buffer = session->bufferSize();
                width = buffer.x;
                height = buffer.y;
                if (width <= 0 || height <= 0) {
                    width = box.w * scale;
                    height = box.h * scale;
                }
            } else if (type == Screenshare::SHARE_REGION) {
                const auto box = session.get()->*captureBoxMember(CaptureBoxMember{});
                if (box.w <= 0 || box.h <= 0)
                    continue;
                kind = "region";
                // The region box is in physical pixels relative to its output.
                x = monitor->m_position.x + box.x / scale;
                y = monitor->m_position.y + box.y / scale;
                width = box.w;
                height = box.h;
            } else if (type == Screenshare::SHARE_MONITOR || type == Screenshare::SHARE_WORKSPACE) {
                kind = type == Screenshare::SHARE_MONITOR ? "monitor" : "workspace";
                x = monitor->m_position.x;
                y = monitor->m_position.y;
                width = monitor->m_transformedSize.x;
                height = monitor->m_transformedSize.y;
            } else {
                continue;
            }
            if (width <= 0 || height <= 0)
                continue;
            if (!first)
                result += ",";
            first = false;
            result += "{\"id\":" + quote(std::format("0x{:x}", reinterpret_cast<uintptr_t>(session.get())))
                + ",\"kind\":" + quote(kind)
                + ",\"monitor\":" + quote(monitor->m_name)
                + ",\"x\":" + number(x)
                + ",\"y\":" + number(y)
                + ",\"source_width\":" + number(width)
                + ",\"source_height\":" + number(height)
                + ",\"scale\":" + number(scale) + "}";
        }
    }
    return result + "]}";
#else
    return "{\"version\":1,\"sessions\":[]}";
#endif
}

std::string status() {
    std::string result = "{\"version\":" + quote(VERSION) + ",\"built_hash\":" + quote(GIT_COMMIT_HASH)
        + ",\"unzoomed_capture\":" + (UNZOOMED_CAPTURE ? "true" : "false")
        + ",\"cursor_exclusion\":" + (CURSOR_EXCLUSION ? "true" : "false") + ",\"prefixes\":[";
    for (size_t i = 0; i < prefixes.size(); ++i) result += (i ? "," : "") + quote(prefixes[i]);
    result += "],\"monitors\":[";
    bool first = true;
    for (const auto& monitor : State::monitorState()->monitors()) {
        int excluded = 0;
        for (const auto& plane : monitor->m_layerSurfaceLayers)
            for (const auto& weak : plane) {
                const auto layer = weak.lock();
                if (matches(layer) && shown(layer)) ++excluded;
            }
        if (!first) result += ",";
        first = false;
        result += "{\"name\":" + quote(monitor->m_name) + ",\"capturing\":" + (monitor->needsACopyFB() ? "true" : "false")
            + ",\"excluded_layers\":" + std::to_string(excluded) + "}";
    }
    return result + "]}";
}

std::string cursorStatus() {
    // False when there is no pointer surface to draw (such as a fullscreen game
    // hiding it) or the pointer is hidden for another reason such as
    // cursor:invisible or input capture. Hyprland's own hide conditions
    // (hide_on_key_press, inactive_timeout, hide_on_touch/tablet) are ignored:
    // they are desktop conveniences and the editor's Hide when idle setting
    // owns hiding the synthetic cursor. Reel records this timeline so the
    // editor hides its synthetic cursor in games and other clients that hide
    // the pointer. `surface` stays separate from `visible` so the recorder can
    // tell its own cursor:invisible fallback from a client hiding the pointer.
    const auto renderer = g_pHyprRenderer.get();
    bool visible = false;
    bool hasSurface = false;
    if (renderer) {
        const bool conditionHidden = renderer->*cursorHiddenByConditionMember(CursorHiddenByConditionMember{});
        hasSurface = renderer->*cursorHasSurfaceMember(CursorHasSurfaceMember{});
        visible = hasSurface && (renderer->shouldRenderCursor() || conditionHidden);
    }
    return std::string{"{\"version\":2,\"visible\":"} + (visible ? "true" : "false")
        + ",\"surface\":" + (hasSurface ? "true" : "false") + "}";
}

// Hyprland's findFunctionsByName canonicalizes /proc/self/exe before scanning
// the executable's symbols. After an in-place compositor update the running
// binary is unlinked, that canonicalization throws, and plugin init fails even
// though the process is healthy. Scan /proc/<pid>/exe directly instead, which
// still reads the running image, and resolve each name with dlsym.
std::vector<SFunctionMatch> findFunctions(const std::string& name) {
    const auto command = std::format("nm -D -j /proc/{}/exe", getpid());
    FILE*      pipe    = popen(command.c_str(), "r");
    if (!pipe)
        return {};
    std::vector<SFunctionMatch> matches;
    char                        line[4096];
    while (fgets(line, sizeof(line), pipe)) {
        std::string symbol{line};
        while (!symbol.empty() && (symbol.back() == '\n' || symbol.back() == '\r'))
            symbol.pop_back();
        if (symbol.empty() || symbol.find(name) == std::string::npos)
            continue;
        if (void* address = dlsym(nullptr, symbol.c_str()))
            matches.push_back({address, symbol, ""});
    }
    pclose(pipe);
    return matches;
}
}

APICALL EXPORT std::string PLUGIN_API_VERSION() { return HYPRLAND_API_VERSION; }

APICALL EXPORT PLUGIN_DESCRIPTION_INFO PLUGIN_INIT(HANDLE owner) {
    handle = owner;
    if (HyprlandAPI::getHyprlandVersion(handle).hash != GIT_COMMIT_HASH)
        throw std::runtime_error("reel-capture-exclude: Hyprland commit mismatch; rebuild the plugin");
    const auto layers = findFunctions("renderLayer");
    const auto mirrors = findFunctions("saveBufferForMirror");
    if (layers.size() != 1 || mirrors.size() != 1)
        throw std::runtime_error("reel-capture-exclude: expected exactly one renderLayer and saveBufferForMirror symbol");
    if (!layerHook.install(layers[0].address, reinterpret_cast<void*>(renderLayer)))
        throw std::runtime_error("reel-capture-exclude: could not hook renderLayer: " + layerHook.error());
    if (!mirrorHook.install(mirrors[0].address, reinterpret_cast<void*>(saveMirror))) {
        layerHook.remove();
        throw std::runtime_error("reel-capture-exclude: could not hook saveBufferForMirror: " + mirrorHook.error());
    }
#if REEL_HYPRLAND_MINOR >= 57
    const auto cursors = findFunctions("renderSoftwareCursorsFor");
    if (cursors.empty()) {
        layerHook.remove();
        mirrorHook.remove();
        throw std::runtime_error("reel-capture-exclude: expected exactly one renderSoftwareCursorsFor symbol");
    }
    if (!cursorHook.install(cursors[0].address, reinterpret_cast<void*>(renderSoftwareCursors))) {
        layerHook.remove();
        mirrorHook.remove();
        throw std::runtime_error("reel-capture-exclude: could not hook renderSoftwareCursorsFor: " + cursorHook.error());
    }
#endif
#if REEL_HYPRLAND_MINOR >= 57
    command = HyprlandAPI::registerHyprCtlCommand(handle, {"reel-exclude", IPC::Socket1::COMMAND_MATCH_PREFIX,
        [](const IPC::Socket1::SRequest& request) -> IPC::Socket1::SResponse {
            std::istringstream input(request.command);
#else
    command = HyprlandAPI::registerHyprCtlCommand(handle, {"reel-exclude", false,
        [](eHyprCtlOutputFormat, std::string request) {
            std::istringstream input(request);
#endif
            std::string name, action, prefix, extra;
            input >> name >> action >> prefix >> extra;
            if (action == "status" && prefix.empty()) return status();
            if (action == "cursor" && prefix.empty()) return cursorStatus();
            if (action == "capture" && prefix.empty()) return captureStatus();
            if ((action == "add" || action == "remove") && !prefix.empty() && extra.empty()) {
                if (action == "add" && std::ranges::find(prefixes, prefix) == prefixes.end()) prefixes.push_back(prefix);
                if (action == "remove") std::erase(prefixes, prefix);
                return status();
            }
            return std::string{"{\"error\":\"usage: reel-exclude status | cursor | capture | add <prefix> | remove <prefix>\"}"};
        }});
    if (!command) {
        layerHook.remove();
        mirrorHook.remove();
#if REEL_HYPRLAND_MINOR >= 57
        cursorHook.remove();
#endif
        throw std::runtime_error("reel-capture-exclude: could not register status command");
    }
    return {"reel-capture-exclude", "Display-only recording overlays", "Reel", VERSION};
}

APICALL EXPORT void PLUGIN_EXIT() {
    layerHook.remove();
    mirrorHook.remove();
#if REEL_HYPRLAND_MINOR >= 57
    cursorHook.remove();
#endif
    if (command) HyprlandAPI::unregisterHyprCtlCommand(handle, command);
    command.reset();
}
