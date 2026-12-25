#include "Exporter.h"
#include "render/VideoDecoding.h"
#include "reel_qt/src/cli.cxxqt.h"
extern "C" int omr_ff_preload(void);
#include "reel_qt/src/editor.cxxqt.h"
#include "reel_qt/src/launcher.cxxqt.h"
#include "reel_qt/src/theme.cxxqt.h"

#include <QGuiApplication>
#include <QLoggingCategory>
#include <algorithm>
#include <chrono>
#include <QFont>
#include <QFontDatabase>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QHash>
#include <QImage>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QIcon>
#include <QProcess>
#include <QQuickStyle>
#include <QQuickItem>
#include <QQuickWindow>
#include <QScreen>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QEventLoop>
#include <QMediaPlayer>
#include <QOffscreenSurface>
#include <QOpenGLContext>
#include <QSocketNotifier>
#include <QQmlContext>
#include <QQmlError>
#include <QStandardPaths>
#include <QTextLayout>
#include <QTextStream>
#include <QTimer>
#include <QRegularExpression>
#include <QRegion>
#include <cerrno>
#include <cstdio>
#include <cstring>
#include <functional>
#include <unistd.h>
#include <csignal>
#include <fcntl.h>
#include <poll.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/un.h>
#include <memory>
#include <optional>
#include <thread>
#include <vector>

#ifndef REEL_VERSION
#define REEL_VERSION "unknown"
#endif

using namespace Reel;

struct ResolvedFonts {
    QString ui;
    QString mono;
};

static QString availableFamily(const QStringList &families, const QStringList &candidates)
{
    for (const QString &candidate : candidates) {
        for (const QString &family : families)
            if (family.compare(candidate, Qt::CaseInsensitive) == 0) return family;
    }
    return {};
}

// The interface face. The monospace one is the theme's (Theme asks fontconfig for it).
static ResolvedFonts resolveFonts()
{
    QString ui = ThemeFonts::bundledUiFamily();
    if (ui.isEmpty()) ui = QFontDatabase::systemFont(QFontDatabase::GeneralFont).family();
    return {ui, {}};
}

static int usage(const QString &error = {})
{
    return reel::cli::usage(error.toStdString());
}

// A stale socket left by a crashed compositor cannot be used for Wayland.
// Probe with a short non-blocking connect so only a listening server counts.
static bool waylandSocketAccepts(const QByteArray &path)
{
    if (path.isEmpty() || path.size() >= int(sizeof(sockaddr_un::sun_path))) return false;
    const int fd = ::socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) return false;
    const int flags = ::fcntl(fd, F_GETFL, 0);
    if (flags >= 0) ::fcntl(fd, F_SETFL, flags | O_NONBLOCK);
    sockaddr_un address {};
    address.sun_family = AF_UNIX;
    std::memcpy(address.sun_path, path.constData(), size_t(path.size()));
    bool alive = false;
    if (::connect(fd, reinterpret_cast<sockaddr *>(&address), sizeof(address)) == 0) {
        alive = true;
    } else if (errno == EINPROGRESS) {
        pollfd pending{fd, POLLOUT, 0};
        if (::poll(&pending, 1, 50) > 0) {
            int error = 0;
            socklen_t length = sizeof(error);
            alive = ::getsockopt(fd, SOL_SOCKET, SO_ERROR, &error, &length) == 0 && error == 0;
        }
    }
    ::close(fd);
    return alive;
}

// The live Wayland socket in the runtime directory. Background renders started
// from a Hyprland keybind or other service can inherit no WAYLAND_DISPLAY or
// DISPLAY; without the socket the exporter falls back to the much slower
// software renderer. Skip stale sockets so the headless fallback still works.
static QByteArray waylandDisplayFromRuntime()
{
    const QByteArray runtime = qgetenv("XDG_RUNTIME_DIR");
    if (runtime.isEmpty()) return {};
    const QDir dir(QString::fromLocal8Bit(runtime));
    QByteArray best;
    qint64 bestSeconds = -1;
    qint64 bestNanos = -1;
    const QStringList entries =
        dir.entryList(QDir::System | QDir::Files | QDir::Hidden | QDir::NoDotAndDotDot);
    for (const QString &name : entries) {
        if (!name.startsWith(QLatin1String("wayland-")) || name.endsWith(QLatin1String(".lock")))
            continue;
        const QByteArray path = QFile::encodeName(dir.filePath(name));
        struct stat info {};
        if (::stat(path.constData(), &info) != 0 || !S_ISSOCK(info.st_mode)) continue;
        if (!waylandSocketAccepts(path)) continue;
        const qint64 seconds = qint64(info.st_mtim.tv_sec);
        const qint64 nanos = qint64(info.st_mtim.tv_nsec);
        if (seconds > bestSeconds || (seconds == bestSeconds && nanos > bestNanos)) {
            best = name.toLocal8Bit();
            bestSeconds = seconds;
            bestNanos = nanos;
        }
    }
    return best;
}

static void configureDebugScreenshot(QQmlApplicationEngine &engine, QGuiApplication &app)
{
    QString path = qEnvironmentVariable("REEL_SCREENSHOT_LIVE");
    if (path.isEmpty()) path = qEnvironmentVariable("REEL_SCREENSHOT");
    if (path.isEmpty() || engine.rootObjects().isEmpty()) return;
    const int captureDelay = qEnvironmentVariableIsSet("REEL_SCREENSHOT_DELAY_MS")
        ? qEnvironmentVariableIntValue("REEL_SCREENSHOT_DELAY_MS")
        : qEnvironmentVariableIsEmpty("REEL_SCREENSHOT_LIVE") ? 3000 : 30000;

    auto *window = qobject_cast<QQuickWindow *>(engine.rootObjects().first());
    if (!window) return;

    const QString size = qEnvironmentVariable("REEL_SCREENSHOT_SIZE");
    const QStringList dimensions = size.toLower().split(QLatin1Char('x'));
    bool widthOk = false;
    bool heightOk = false;
    const int width = dimensions.value(0).toInt(&widthOk);
    const int height = dimensions.value(1).toInt(&heightOk);
    if (dimensions.size() == 2 && widthOk && heightOk && width > 0 && height > 0) {
        if (qEnvironmentVariableIsEmpty("REEL_SCREENSHOT_LIVE"))
            window->setMinimumSize(QSize(1, 1));
        window->resize(width, height);
    }

    static const QHash<QString, int> panels{
        {QStringLiteral("background"), 0}, {QStringLiteral("shape"), 1},
        {QStringLiteral("cursor"), 2}, {QStringLiteral("zoom"), 3},
        {QStringLiteral("clip"), 4}, {QStringLiteral("camera"), 5},
        {QStringLiteral("keystrokes"), 6}, {QStringLiteral("audio"), 7}
    };
    const QString panel = qEnvironmentVariable("REEL_SCREENSHOT_PANEL").toLower();
    if (panels.contains(panel)) {
        if (QObject *sidePanel = window->findChild<QObject *>(QStringLiteral("sidePanel")))
            sidePanel->setProperty("section", panels.value(panel));
        if (QObject *editorObject = engine.rootContext()->contextProperty(QStringLiteral("editor")).value<QObject *>()) {
            if (panel == QLatin1String("zoom")) {
                const QVariantList zooms = editorObject->property("zooms").toList();
                if (!zooms.isEmpty())
                    editorObject->setProperty("selectedZoomId", zooms.first().toMap().value(QStringLiteral("id")));
            } else if (panel == QLatin1String("clip")) {
                const QVariantList clips = editorObject->property("clips").toList();
                if (!clips.isEmpty())
                    editorObject->setProperty("selectedClipId", clips.first().toMap().value(QStringLiteral("id")));
            }
        }
    }
    const QString forcedHoverHandle = qEnvironmentVariable("REEL_SCREENSHOT_HOVER_HANDLE").toLower();
    const QString forcedDragHandle = qEnvironmentVariable("REEL_SCREENSHOT_DRAG_HANDLE").toLower();
    const QString forcedSelectHandle = qEnvironmentVariable("REEL_SCREENSHOT_SELECT_HANDLE").toLower();
    const QString forcedHandle = !forcedDragHandle.isEmpty() ? forcedDragHandle
        : !forcedHoverHandle.isEmpty() ? forcedHoverHandle : forcedSelectHandle;
    if (forcedHandle == QLatin1String("clip-right") || forcedHandle == QLatin1String("zoom-left")) {
        const bool clipHandle = forcedHandle.startsWith(QLatin1String("clip"));
        const QString prefix = clipHandle ? QStringLiteral("clipTrimHandle-")
                                          : QStringLiteral("zoomTrimHandle-");
        const QString suffix = clipHandle ? QStringLiteral("-right")
                                          : QStringLiteral("-left");
        QTimer::singleShot(std::min(1500, captureDelay / 2), window,
                           [window, prefix, suffix, forcedHoverHandle, forcedDragHandle] {
            std::function<QQuickItem *(QQuickItem *)> findItem =
                [&](QQuickItem *item) -> QQuickItem * {
                if (item->objectName().startsWith(prefix) && item->objectName().endsWith(suffix))
                    return item;
                for (QQuickItem *child : item->childItems())
                    if (QQuickItem *match = findItem(child)) return match;
                return nullptr;
            };
            if (QObject *handle = findItem(window->contentItem())) {
                handle->setProperty("debugHovered", !forcedHoverHandle.isEmpty()
                                                           || !forcedDragHandle.isEmpty());
                handle->setProperty("debugDragging", !forcedDragHandle.isEmpty());
            }
        });
    }
    if (qEnvironmentVariable("REEL_SCREENSHOT_PICK_ZOOM") == QLatin1String("1"))
        if (QObject *editor = engine.rootContext()->contextProperty(QStringLiteral("editor")).value<QObject *>())
            editor->setProperty("pickingZoomTarget", true);

    bool screenshotTimeOk = false;
    QString screenshotSeek = qEnvironmentVariable("REEL_SCREENSHOT_SEEK");
    if (screenshotSeek.isEmpty()) screenshotSeek = qEnvironmentVariable("REEL_SCREENSHOT_TIME");
    const double screenshotTime = screenshotSeek.toDouble(&screenshotTimeOk);
    if (screenshotTimeOk) {
        if (QObject *editor = engine.rootContext()->contextProperty(QStringLiteral("editor")).value<QObject *>()) {
            // REEL_SCREENSHOT_PLAY_TO_END=1 first plays the clip to its end (letting the player
            // reach EndOfMedia) before seeking, so scrub-after-end rendering can be verified.
            const bool playToEnd = qEnvironmentVariableIntValue("REEL_SCREENSHOT_PLAY_TO_END") == 1;
            if (playToEnd) {
                QTimer::singleShot(400, editor, [editor] {
                    const double duration = editor->property("duration").toDouble();
                    QMetaObject::invokeMethod(editor, "seek", Q_ARG(double, std::max(0.0, duration - 1.5)));
                    QMetaObject::invokeMethod(editor, "play");
                });
            }
            // REEL_SCREENSHOT_NO_PAUSE=1 seeks the way a playhead drag does (no pause first).
            const bool noPause = qEnvironmentVariableIntValue("REEL_SCREENSHOT_NO_PAUSE") == 1;
            QTimer::singleShot(captureDelay - 400, editor, [editor, screenshotTime, noPause] {
                if (!noPause) QMetaObject::invokeMethod(editor, "pause");
                QMetaObject::invokeMethod(editor, "seek", Q_ARG(double, screenshotTime));
            });
        }
    }

    const QJsonObject projectValues = QJsonDocument::fromJson(
        qEnvironmentVariable("REEL_SCREENSHOT_PROJECT_VALUES").toUtf8()).object();
    if (!projectValues.isEmpty()) {
        if (QObject *editor = engine.rootContext()->contextProperty(QStringLiteral("editor")).value<QObject *>()) {
            for (auto it = projectValues.constBegin(); it != projectValues.constEnd(); ++it) {
                QMetaObject::invokeMethod(editor, "setProjectValue",
                                          Q_ARG(QString, it.key()),
                                          Q_ARG(QVariant, it.value().toVariant()),
                                          Q_ARG(bool, false));
            }
        }
    }

    const QString screenshotView = qEnvironmentVariable("REEL_SCREENSHOT_VIEW");
    if (!screenshotView.isEmpty()) {
        QTimer::singleShot(250, window, [window, screenshotView] {
            QMetaObject::invokeMethod(window, "prepareScreenshot",
                                      Q_ARG(QVariant, QVariant(screenshotView)));
        });
    }

    QTimer::singleShot(captureDelay, &app, [&app, window, path] {
        QDir().mkpath(QFileInfo(path).absolutePath());
        const QImage image = window->grabWindow();
        const bool saved = !image.isNull() && image.save(path);
        if (!saved) QTextStream(stderr) << "reel: could not save UI screenshot to " << path << '\n';
        if (!qEnvironmentVariableIsSet("REEL_SCREENSHOT_KEEP_OPEN")) app.exit(saved ? 0 : 2);
    });
}

static void reportQmlWarnings(QQmlApplicationEngine &engine)
{
    // QQmlApplicationEngine installs a file selector, which checks every URL QML loads (each
    // icon, image and component) for "+selector" directories reel doesn't have.
    const QList<QQmlAbstractUrlInterceptor *> interceptors = engine.urlInterceptors();
    for (QQmlAbstractUrlInterceptor *interceptor : interceptors) engine.removeUrlInterceptor(interceptor);
    QObject::connect(&engine, &QQmlApplicationEngine::warnings, [](const QList<QQmlError> &warnings) {
        for (const QQmlError &warning : warnings)
            QTextStream(stderr) << warning.toString() << '\n';
    });
}

static int exportCommand(const QStringList &arguments)
{
    if (arguments.isEmpty()) return usage(QStringLiteral("export requires a bundle"));
    ExportOptions options;
    options.bundlePath = reel::cli::resolveLegacyPath(arguments.first().toStdString());
    for (int i = 1; i < arguments.size(); ++i) {
        const QString arg = arguments[i];
        if (arg == QLatin1String("-o") || arg == QLatin1String("--fps")
            || arg == QLatin1String("--width") || arg == QLatin1String("--quality")
            || arg == QLatin1String("--gif-fps") || arg == QLatin1String("--gif-width")) {
            if (++i >= arguments.size()) return usage(QStringLiteral("%1 requires a value").arg(arg));
            const QString value = arguments[i];
            if (arg == QLatin1String("-o")) options.outputPath = QFileInfo(value).absoluteFilePath();
            else if (arg == QLatin1String("--fps")) options.fps = value.toInt();
            else if (arg == QLatin1String("--width")) options.width = value.toInt();
            else if (arg == QLatin1String("--quality")) options.quality = value;
            else if (arg == QLatin1String("--gif-fps")) options.gifFps = value.toInt();
            else options.gifWidth = value.toInt();
        } else if (arg == QLatin1String("--timing")) options.timing = true;
        else return usage(QStringLiteral("unknown export option %1").arg(arg));
    }
    if (options.outputPath.isEmpty()) return usage(QStringLiteral("export requires -o <file>"));
    if (!options.outputPath.endsWith(QStringLiteral(".mp4"), Qt::CaseInsensitive)
        && !options.outputPath.endsWith(QStringLiteral(".gif"), Qt::CaseInsensitive))
        return usage(QStringLiteral("export output must end in .mp4 or .gif"));
    if (options.fps < 0 || options.width < 0 || options.gifFps < 0 || options.gifWidth < 0)
        return usage(QStringLiteral("frame rate and size options must be positive"));
    const QStringList qualities{QStringLiteral("low"), QStringLiteral("medium"), QStringLiteral("high"),
        QStringLiteral("best"), QStringLiteral("web"), QStringLiteral("web-low"), QStringLiteral("web-high"),
        QStringLiteral("social"), QStringLiteral("studio")};
    if (!options.quality.isEmpty() && !qualities.contains(options.quality))
        return usage(QStringLiteral("invalid quality %1").arg(options.quality));

    Exporter exporter;
    bool success = false;
    QString failure;
    QObject::connect(&exporter, &Exporter::progress, [](int frame, int total) {
        if (frame == total || frame == 1 || frame % 10 == 0)
            QTextStream(stderr) << '\r' << "Exporting " << frame << '/' << total << Qt::flush;
        if (frame == total) QTextStream(stderr) << "  Finishing encoding..." << Qt::flush;
    });
    QObject::connect(&exporter, &Exporter::finished, [&](const QString &path) {
        success = true;
        QTextStream(stderr) << '\n';
        QTextStream(stdout) << path << '\n';
    });
    QObject::connect(&exporter, &Exporter::failed, [&](const QString &message) { failure = message; });
    exporter.exportBundle(options);
    if (!success) {
        QTextStream(stderr) << '\n' << "reel: " << failure << '\n';
        return 1;
    }
    return 0;
}

// Whether Hyprland took a hyprctl request: it answers `ok`, and a refusal comes back with exit
// status 0 all the same.
static bool hyprctlAccepted(const QStringList &arguments)
{
    QProcess request;
    request.start(QStringLiteral("hyprctl"), arguments);
    return request.waitForFinished(3000) && request.exitCode() == 0
        && request.readAllStandardOutput().trimmed() == "ok";
}

static void configureOverlayRule(const QString &scope)
{
    // Named Lua rules merge effects. Retire the previous rule before adding ours.
    const QString expression = QStringLiteral(
        "hl.layer_rule({ name = '%1-private', enabled = false }); "
        "hl.layer_rule({ name = '%1-display', match = { namespace = '%1' }, no_anim = true })").arg(scope);
    // Hyprland 0.56 with a hyprlang configuration (Omarchy's stable channel) answers eval with
    // "eval is only supported with the lua config manager" and takes the rule as a keyword.
    if (!hyprctlAccepted({QStringLiteral("eval"), expression})
        && !hyprctlAccepted({QStringLiteral("keyword"), QStringLiteral("layerrule"),
                             QStringLiteral("no_anim on, match:namespace %1").arg(scope)}))
        qWarning().noquote() << "reel: could not apply the overlay animation rule";
}

// `reel edit --wait <pid> <bundle>` warms Qt, the editor's QML, the GL driver and Qt
// Multimedia until the process that started it signals that the bundle is ready. The
// main recorder path opens `reel edit <bundle>` directly; the wait mode stays for callers
// that launch the editor before the save finishes.
static int s_openPipe[2] = {-1, -1};

static void requestOpen(int, siginfo_t *info, void *)
{
    const char byte = char(info && info->si_code == SI_QUEUE ? info->si_value.sival_int & 0x7f : 0);
    [[maybe_unused]] const ssize_t written = ::write(s_openPipe[1], &byte, 1);
}

static bool waitingEditor(int argc, char **argv)
{
    return argc == 5 && std::strcmp(argv[1], "edit") == 0 && std::strcmp(argv[2], "--wait") == 0;
}

// First thing in main: the recorder checks the handler is installed (SigCgt, or the bar's pid
// file) before signalling.
static void installOpenRequest()
{
    if (::pipe2(s_openPipe, O_CLOEXEC | O_NONBLOCK) != 0) return;
    struct sigaction action {};
    action.sa_sigaction = requestOpen;
    sigemptyset(&action.sa_mask);
    action.sa_flags = SA_RESTART | SA_SIGINFO;
    ::sigaction(SIGUSR1, &action, nullptr);
}

// Lays out the printable ASCII range in each family, size and weight the editor's text uses:
// the font engines and glyph metrics are then cached for its first layout (15 ms of it).
static void warmFonts(const QObject &theme)
{
    QString sample;
    for (char16_t c = 0x20; c < 0x7f; ++c) sample += QChar(c);
    sample += QStringLiteral("·—–…×←→↑↓⌘⇧⌥");
    QList<int> sizes;
    const QVariantMap type = theme.property("type").toMap();
    for (const QVariant &size : type) sizes << size.toInt() << size.toInt() - 1;
    const QStringList families{theme.property("fontFamily").toString(), theme.property("monoFamily").toString()};
    for (const QString &family : families) {
        for (const int size : std::as_const(sizes)) {
            if (size <= 0) continue;
            for (const QFont::Weight weight : {QFont::Normal, QFont::Medium, QFont::DemiBold, QFont::Bold}) {
                QFont font(family);
                font.setPixelSize(size);
                font.setWeight(weight);
                QTextLayout layout(sample, font);
                layout.beginLayout();
                layout.createLine();
                layout.endLayout();
            }
        }
    }
}

static void warmEditor(QQmlApplicationEngine &engine, std::unique_ptr<QQmlComponent> &main, const QObject &theme)
{
    warmFonts(theme);
    // Compiling Main.qml loads every type and import it uses; the engine keeps the compiled
    // units, so the load after Stop only creates the objects.
    main = std::make_unique<QQmlComponent>(&engine, QUrl(QStringLiteral("qrc:/qt/qml/Reel/Main.qml")),
                                           QQmlComponent::PreferSynchronous);
    // The driver's first context (and its shader cache) and the scene graph's render loop.
    {
        QOffscreenSurface surface;
        surface.create();
        QOpenGLContext context;
        if (context.create() && context.makeCurrent(&surface)) context.doneCurrent();
    }
    { QQuickWindow warm; }
    // Qt Multimedia's backend (the FFmpeg plugin and its hardware probes).
    { QMediaPlayer player; }
}

// Waits for the signal: its flags, or -1 when `starterPid` exited without sending it (after
// `graceMs` more, for a signal on its way).
static int waitForOpenRequest(qint64 starterPid, int graceMs)
{
    int flags = -1;
    QEventLoop loop;
    auto requested = [&] {
        char byte;
        if (flags < 0 && ::read(s_openPipe[0], &byte, 1) == 1) flags = byte;
        return flags >= 0;
    };
    if (requested()) return flags;
    QSocketNotifier openNotifier(s_openPipe[0], QSocketNotifier::Read);
    QObject::connect(&openNotifier, &QSocketNotifier::activated, &loop, [&] { if (requested()) loop.quit(); });
    const int starter = int(::syscall(SYS_pidfd_open, pid_t(starterPid), 0));
    if (starter < 0) {
        QTimer::singleShot(graceMs, &loop, &QEventLoop::quit);
        loop.exec();
        requested();
        return flags;
    }
    QSocketNotifier starterNotifier(starter, QSocketNotifier::Read);
    QObject::connect(&starterNotifier, &QSocketNotifier::activated, &loop, [&] {
        starterNotifier.setEnabled(false);
        QTimer::singleShot(graceMs, &loop, [&] { requested(); loop.quit(); });
    });
    loop.exec();
    ::close(starter);
    requested();
    return flags;
}

int main(int argc, char **argv)
{
    if (waitingEditor(argc, argv)) installOpenRequest();
    reel::cli::installMessageHandler();
    reel::cli::migrateLegacyRecordings();
    const bool exporting = argc > 1 && QByteArray(argv[1]) == "export";
    const bool graphical = argc == 1 || (argc > 1 && QByteArray(argv[1]) == "edit");
    // Opening a recording runs ffprobe and reads its project and input log, and the theme asks
    // fc-match and hyprctl: start them now, so they overlap Qt's own start-up.
    if (argc == 3 && QByteArray(argv[1]) == "edit") {
        const QString bundle = reel::cli::resolveLegacyPath(QString::fromLocal8Bit(argv[2]).toStdString());
        reel::cli::preloadEditor(bundle.toStdString());
    }
    if (graphical) reel::cli::prefetchTheme();
    // FFmpeg's libraries are opened, not linked (ffmpeg_dl.h): a window process opens them on a
    // thread now, so Qt Multimedia's FFmpeg plugin, which links them, finds them loaded.
    if (graphical || exporting) std::thread([] { omr_ff_preload(); }).detach();
    if (graphical) {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }
    // Screenshot mode must be independent of compositor capture and GPU backend quirks.
    // It still exercises the real QML window and QQuickWindow::grabWindow().
    if (!qEnvironmentVariableIsEmpty("REEL_SCREENSHOT")) {
        qputenv("QT_QPA_PLATFORM", "offscreen");
        qputenv("QT_QPA_PLATFORMTHEME", QByteArray());
    }
    if (exporting && qEnvironmentVariableIsEmpty("WAYLAND_DISPLAY")
        && qEnvironmentVariableIsEmpty("DISPLAY")
        && qgetenv("QT_QPA_PLATFORM") != "offscreen"
        && qgetenv("QT_QPA_PLATFORM") != "minimal") {
        const QByteArray display = waylandDisplayFromRuntime();
        if (!display.isEmpty()) qputenv("WAYLAND_DISPLAY", display);
    }
    if (qEnvironmentVariableIsEmpty("WAYLAND_DISPLAY")
        && qEnvironmentVariableIsEmpty("DISPLAY")) {
        if (qEnvironmentVariableIsEmpty("QT_QPA_PLATFORM")) qputenv("QT_QPA_PLATFORM", "offscreen");
        qputenv("QT_QPA_PLATFORMTHEME", QByteArray());
    }
    configureVideoDecoding();
    if (exporting) {
        const bool headless = qEnvironmentVariableIsEmpty("WAYLAND_DISPLAY")
                           && qEnvironmentVariableIsEmpty("DISPLAY");
        if (headless) QQuickWindow::setSceneGraphBackend(QStringLiteral("software"));
        else QQuickWindow::setGraphicsApi(QSGRendererInterface::OpenGL);
    }
    if (graphical) {
        if (qEnvironmentVariable("QT_QPA_PLATFORM") == QLatin1String("offscreen"))
            QQuickWindow::setSceneGraphBackend(QStringLiteral("software"));
        else QQuickWindow::setGraphicsApi(QSGRendererInterface::OpenGL);
    }
    // Qt registers the app with the host portal while QGuiApplication starts.
    // The desktop file name must be known before that first registration.
    QGuiApplication::setDesktopFileName(QStringLiteral("reel"));
    QGuiApplication app(argc, argv);
    app.setApplicationName(QStringLiteral("reel"));
    app.setOrganizationName(QStringLiteral("reel"));
    app.setApplicationVersion(QStringLiteral(REEL_VERSION));
    if (graphical) {
        // Every icon is a bundled SVG, but QQuickIconImage still asks the icon theme for each
        // (QIconLoader parsing index.theme files and testing every directory of the theme and
        // its parents): 120 ms of the editor's start. A search path holding no theme ends
        // those lookups at once (an empty list would mean the system's paths).
        QIcon::setThemeSearchPaths({QStringLiteral(":/reel/no-icon-themes")});
        QIcon::setFallbackSearchPaths({});
    }
    const ResolvedFonts resolvedFonts = resolveFonts();
    QFont applicationFont(resolvedFonts.ui);
    applicationFont.setPixelSize(qRound(reel::theme::shellFontBaseSize() * 1.083));
    QGuiApplication::setFont(applicationFont);
    ThemeFonts::setConfiguredFamily(resolvedFonts.ui);
    if (graphical && qEnvironmentVariable("REEL_DEBUG") == QLatin1String("1"))
        QTextStream(stderr) << "reel: application font " << resolvedFonts.ui
                            << " at " << applicationFont.pixelSize() << " px\n";
    const QStringList args = app.arguments();
    if (args.size() < 2) {
        // The panel is the recorder now. With no bundle to open, show the editor's
        // empty window instead of a second capture UI.
        Theme theme;
        Launcher launcher;
        QQmlApplicationEngine engine;
        reportQmlWarnings(engine);
        engine.rootContext()->setContextProperty(QStringLiteral("theme"), &theme);
        engine.rootContext()->setContextProperty(QStringLiteral("launcher"), &launcher);
        QObject::connect(&launcher, &Launcher::quitRequested, &app, &QCoreApplication::quit);
        engine.load(QUrl(QStringLiteral("qrc:/qt/qml/Reel/Welcome.qml")));
        if (engine.rootObjects().isEmpty()) return 2;
        configureDebugScreenshot(engine, app);
        return app.exec();
    }
    const QString command = args[1];
    if (command == QLatin1String("probe")) {
        if (args.size() != 3) return usage(QStringLiteral("probe requires a bundle"));
        return reel::cli::probe(reel::cli::resolveLegacyPath(args[2].toStdString()).toStdString());
    }
    if (command == QLatin1String("export")) return exportCommand(args.mid(2));
    if (command == QLatin1String("edit")) {
        const bool waiting = waitingEditor(argc, argv);
        if (args.size() != 3 && !waiting) return usage(QStringLiteral("edit requires a bundle"));
        const QString bundle = reel::cli::resolveLegacyPath(args[waiting ? 4 : 2].toStdString());
        std::unique_ptr<Theme> waitingTheme;
        std::unique_ptr<QQmlApplicationEngine> waitingEngine;
        std::unique_ptr<QQmlComponent> warmMain;
        if (waiting) {
            waitingTheme = std::make_unique<Theme>();
            waitingEngine = std::make_unique<QQmlApplicationEngine>();
            reportQmlWarnings(*waitingEngine);
            waitingEngine->rootContext()->setContextProperty(QStringLiteral("theme"), waitingTheme.get());
            warmEditor(*waitingEngine, warmMain, *waitingTheme);
            // A signal sent just before the recorder exited may still be on its way to a thread.
            if (waitForOpenRequest(args[3].toLongLong(), 100) < 0) return 0;
        }
        Editor editor(bundle);
        if (!editor.isValid()) {
            QTextStream(stderr) << "reel: " << editor.errorString() << '\n';
            return 1;
        }
        std::unique_ptr<Theme> ownTheme = waiting ? std::move(waitingTheme) : std::make_unique<Theme>();
        Theme &theme = *ownTheme;
        std::unique_ptr<QQmlApplicationEngine> ownEngine = waiting ? std::move(waitingEngine) : std::make_unique<QQmlApplicationEngine>();
        QQmlApplicationEngine &engine = *ownEngine;
        if (!waiting) reportQmlWarnings(engine);
        engine.rootContext()->setContextProperty(QStringLiteral("theme"), &theme);
        engine.rootContext()->setContextProperty(QStringLiteral("editor"), &editor);
        engine.rootContext()->setContextProperty(QStringLiteral("comp"), &editor);
        QObject::connect(&theme, &Theme::sourceChanged, &editor, &Editor::refreshOmarchyTheme);
        engine.load(QUrl(QStringLiteral("qrc:/qt/qml/Reel/Main.qml")));
        if (engine.rootObjects().isEmpty()) return 2;
        if (qEnvironmentVariableIntValue("REEL_PREVIEW_STATS") == 1)
            QTimer::singleShot(1500, &editor, &Editor::play);
        configureDebugScreenshot(engine, app);
        return app.exec();
    }
    if (command == QLatin1String("--version") || command == QLatin1String("-V")) {
        QTextStream(stdout) << "reel " << REEL_VERSION << '\n';
        return 0;
    }
    if (command == QLatin1String("--help") || command == QLatin1String("-h")
        || command == QLatin1String("help")) return usage();
    return usage(QStringLiteral("unknown command %1").arg(command));
}
