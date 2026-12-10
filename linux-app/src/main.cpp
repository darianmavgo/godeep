// godeep-ui — the native Omarchy window for a godeep running in the
// background (`godeep --tray`). It talks to the daemon over its control
// socket and starts it when nothing answers. docs/linux/TargetOmarchy.md.

#include <QCommandLineParser>
#include <QGuiApplication>
#include <QIcon>
#include <QQmlApplicationEngine>
#include <QQmlContext>
#include <QQuickStyle>
#include <QUrl>

#include "backend.h"
#include "theme.h"
#include "translator.h"
#include "viewhost.h"

int main(int argc, char *argv[]) {
    // The app id, set before the application exists: Qt gives it to the
    // desktop portal (host Registry) and to Wayland as the window's app id,
    // so Hyprland and the launcher match the window to godeep.desktop and
    // its icon, and the tray can find it to raise it. Set any later, Qt's
    // first portal call (the theme's Settings.ReadAll) can come before the
    // registration, and the portal refuses it ("Connection already
    // associated with an application ID").
    QGuiApplication::setDesktopFileName("godeep");
    QGuiApplication app(argc, argv);
    app.setApplicationName("godeep-ui");
    app.setApplicationVersion("0.1.0");

    app.setWindowIcon(QIcon::fromTheme("godeep"));

    QCommandLineParser parser;
    parser.setApplicationDescription("Native window for the godeep daemon");
    parser.addHelpOption();
    parser.addVersionOption();
    QCommandLineOption pageOption("page", "Open on page: hub, shell, files, procs, devices, logs or focus.", "page", "hub");
    QCommandLineOption socketOption("socket", "The daemon's control socket.", "path");
    parser.addOption(pageOption);
    parser.addOption(socketOption);
    parser.process(app);

    QQuickStyle::setStyle("Material");

    // Installed before anything is translated, and every qsTr() binding is
    // re-evaluated when the Omarchy language changes.
    Translator translator;
    app.installTranslator(&translator);

    Theme theme;
    Backend backend(parser.value(socketOption));
    // A second launch hands its page to the window already open and leaves.
    QObject::connect(&backend, &Backend::handedOff, &app, &QCoreApplication::quit, Qt::QueuedConnection);

    ViewHost::setBackend(&backend);
    qmlRegisterType<ViewHost>("GoDeep", 1, 0, "GoDeepView");
    QQmlApplicationEngine engine;
    QObject::connect(&translator, &Translator::changed, &engine, &QQmlEngine::retranslate);
    engine.rootContext()->setContextProperty("translator", &translator);
    engine.rootContext()->setContextProperty("theme", &theme);
    engine.rootContext()->setContextProperty("backend", &backend);
    engine.load(QUrl("qrc:/Main.qml"));
    if (engine.rootObjects().isEmpty())
        return 1;

    backend.start(parser.value(pageOption));
    return app.exec();
}
