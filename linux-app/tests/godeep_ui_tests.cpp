#include <QDir>
#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QFileInfo>
#include <QProcess>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QtTest>

#include "backend.h"
#include "daemonlauncher.h"
#include "hostipcclient.h"
#include "shellsession.h"
#include "theme.h"
#include "translator.h"
#include "safearea.h"
#include "viewhost.h"

#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickWindow>
#include <QQmlContext>

// The real godeep daemon (build/godeep, made by bin/build) in a private
// runtime and config directory. With no session bus there, it runs without
// a tray icon, so tests never touch the desktop's bar.
class Daemon {
public:
    Daemon() {
        QVERIFY(dir.isValid());
        const QString exe = QCoreApplication::applicationDirPath() + "/../godeep";
        if (!QFileInfo(exe).isExecutable())
            QSKIP("build/godeep is missing: run bin/build first");
        QDir(dir.path()).mkpath("run");
        QFile::setPermissions(dir.filePath("run"), QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
        QProcessEnvironment env = QProcessEnvironment::systemEnvironment();
        env.insert("XDG_RUNTIME_DIR", dir.filePath("run"));
        env.insert("XDG_CONFIG_HOME", dir.filePath("config"));
        env.insert("GODEEP_HOST_DIR", dir.path());
        env.remove("DBUS_SESSION_BUS_ADDRESS");
        process.setProcessEnvironment(env);
        process.setWorkingDirectory(dir.path());
        process.setProcessChannelMode(QProcess::ForwardedErrorChannel);
        process.start(exe, {"--tray"});
        QVERIFY(process.waitForStarted(5000));
        QTRY_VERIFY_WITH_TIMEOUT(QFileInfo::exists(socketPath()), 10000);
    }
    ~Daemon() {
        // SIGTERM is godeep's power-off request: it shuts down cleanly.
        process.terminate();
        if (!process.waitForFinished(5000))
            process.kill();
    }
    QString socketPath() const { return dir.filePath("run/godeep/control.sock"); }

    QTemporaryDir dir;
    QProcess process;
};

class GodeepUiTests : public QObject {
    Q_OBJECT

private slots:
    void frameRoundTrip()
    {
        QByteArray wire = hostipc::encodeFrame(7, hostipc::Data, "abc");
        QCOMPARE(wire.size(), hostipc::HeaderLength + 3);
        QCOMPARE(wire.left(9), QByteArray::fromHex("000000030000000703"));
        wire += hostipc::encodeFrame(9, hostipc::Close);
        hostipc::Frame f;
        QVERIFY(hostipc::takeFrame(wire, f));
        QCOMPARE(f.streamId, 7u);
        QCOMPARE(f.kind, quint8(hostipc::Data));
        QCOMPARE(f.payload, QByteArray("abc"));
        QVERIFY(hostipc::takeFrame(wire, f));
        QCOMPARE(f.streamId, 9u);
        QVERIFY(f.payload.isEmpty());
        QVERIFY(wire.isEmpty());
    }

    void takeFrameWaitsForWholeFrame()
    {
        QByteArray wire = hostipc::encodeFrame(1, hostipc::Data, "hello");
        QByteArray partial = wire.left(11);
        hostipc::Frame f;
        QVERIFY(!hostipc::takeFrame(partial, f));
        QCOMPARE(partial.size(), 11);
    }

    void takeFrameRefusesHugeFrames()
    {
        QByteArray wire = QByteArray::fromHex("7fffffff0000000103");
        hostipc::Frame f;
        QString error;
        QVERIFY(!hostipc::takeFrame(wire, f, &error));
        QVERIFY(!error.isEmpty());
    }

    // godeep's Focus view (kernel/views/focus.qml) loads whole once; then
    // an input changes godeep's data and the page changes by patches: the
    // title is the same object with new text, not a new page.
    void viewHostPatchesInPlace()
    {
        Daemon daemon;
        if (QTest::currentTestFailed())
            return;
        Backend backend(daemon.socketPath());
        backend.start("focus");
        QTRY_VERIFY(backend.connected());
        ViewHost::setBackend(&backend);
        qmlRegisterType<ViewHost>("GoDeep", 1, 0, "GoDeepView");
        QQmlEngine engine;
        QQmlComponent c(&engine);
        c.setData("import QtQuick\nimport GoDeep 1.0\nGoDeepView { view: \"focus\"; width: 600 }", QUrl("qrc:/test-host.qml"));
        std::unique_ptr<QObject> obj(c.create());
        QVERIFY2(obj, qPrintable(c.errorString()));
        auto *host = qobject_cast<ViewHost *>(obj.get());
        QQuickItem *title = nullptr;
        QTRY_VERIFY_WITH_TIMEOUT((title = host->findChild<QQuickItem *>("title")) != nullptr, 10000);
        QCOMPARE(host->error(), QString());
        QCOMPARE(title->property("text").toString(), QString("Focus: off"));
        QVERIFY(host->implicitHeight() > 100);

        auto *site = host->findChild<QQuickItem *>("site");
        QVERIFY(site);
        site->setProperty("text", "example.org");
        host->input("block", "click", "");
        QTRY_VERIFY_WITH_TIMEOUT(host->findChild<QQuickItem *>("unblock_" + QByteArray("example.org").toHex()) != nullptr, 10000);
        host->input("start_25m", "click", "");
        QTRY_VERIFY_WITH_TIMEOUT(title->property("text").toString().startsWith("Focus: blocking"), 10000);
        QCOMPARE(host->findChild<QQuickItem *>("title"), title); // patched, not recreated
        QCOMPARE(host->findChild<QQuickItem *>("start_25m")->property("enabled").toBool(), false);
        host->input("stop", "click", "");
        QTRY_VERIFY(!host->findChild<QQuickItem *>("note")->property("text").toString().isEmpty());
        QCOMPARE(host->error(), QString());
    }

    // Notes is a full-window view in the Banquet bar frame
    // (pkg/banquetframe, kernel/views/notes.qml): bar, navigator, editor,
    // status line. Typing makes a note in the daemon's godeep.db and the
    // navigator shows it. With GODEEP_UI_SHOTS=DIR the window is saved as
    // DIR/notes.png, as `make launch linux` draws it.
    void notesViewInBanquetFrame()
    {
        Daemon daemon;
        if (QTest::currentTestFailed())
            return;
        Backend backend(daemon.socketPath());
        backend.start("notes");
        QTRY_VERIFY(backend.connected());
        ViewHost::setBackend(&backend);
        qmlRegisterType<ViewHost>("GoDeep", 1, 0, "GoDeepView");
        Theme theme;
        QQmlEngine engine;
        engine.rootContext()->setContextProperty("theme", &theme);
        QQmlComponent c(&engine);
        c.setData("import QtQuick\nimport QtQuick.Controls\nimport QtQuick.Controls.Material\nimport GoDeep 1.0\n"
                  "ApplicationWindow { width: 1100; height: 640; visible: true; color: \"#0e0e10\"\n"
                  "  Material.theme: Material.Dark; Material.accent: theme.accent\n"
                  "  property alias host: v\n"
                  "  GoDeepView { id: v; view: \"notes\"; anchors.fill: parent; fill: true } }",
                  QUrl("qrc:/test-notes.qml"));
        std::unique_ptr<QObject> obj(c.create());
        QVERIFY2(obj, qPrintable(c.errorString()));
        auto *window = qobject_cast<QQuickWindow *>(obj.get());
        QVERIFY(window);
        auto *host = obj->property("host").value<ViewHost *>();
        QVERIFY(host);
        QQuickItem *bar = nullptr;
        QTRY_VERIFY_WITH_TIMEOUT((bar = host->findChild<QQuickItem *>("bar_0")) != nullptr, 10000);
        QCOMPARE(host->error(), QString());
        QCOMPARE(bar->property("text").toString(), QString("notes/"));
        auto *root = host->findChild<QQuickItem *>("root");
        QVERIFY(root);
        QCOMPARE(root->height(), 640.0); // the view fills the page

        // Type two notes the way the editor's onTextChanged does.
        QQuickItem *ed = nullptr;
        auto editor = [&] {
            for (auto *i : host->findChildren<QQuickItem *>())
                if (i->objectName().startsWith("ed_"))
                    return i;
            return (QQuickItem *)nullptr;
        };
        QTRY_VERIFY((ed = editor()) != nullptr);
        host->input(ed->objectName(), "change", "Trip to Lisbon\nflights on the 14th, hotel in Alfama");
        QTRY_VERIFY_WITH_TIMEOUT(host->findChild<QQuickItem *>("status")->property("text").toString().startsWith("Saved"), 10000);
        const QString first = ed->objectName(); // ed is deleted when it is replaced
        host->input("b_" + QByteArray("new").toHex(), "click", "");
        QTRY_VERIFY_WITH_TIMEOUT(editor() && editor()->objectName() != first, 10000);
        ed = editor();
        host->input(ed->objectName(), "change", "Groceries\neggs, milk, coffee beans");
        ed->setProperty("text", "Groceries\neggs, milk, coffee beans");
        QTRY_VERIFY_WITH_TIMEOUT(bar->property("text").toString().startsWith("notes/2"), 10000);
        QTest::qWait(400); // the list's patches
        QCOMPARE(host->error(), QString());

        // By now the compositor has placed the window: the bar grows by
        // the notch band its top is in (0 away from a notch) and keeps
        // its controls below it.
        auto *frameBar = host->findChild<QQuickItem *>("frame_bar");
        QVERIFY(frameBar);
        QTRY_COMPARE(frameBar->height(), 44 + host->safeTop());
        QCOMPARE(host->findChild<QQuickItem *>("frame_tools")->y(), host->safeTop());

        const QString dir = qEnvironmentVariable("GODEEP_UI_SHOTS");
        if (!dir.isEmpty())
            QVERIFY(window->grabWindow().save(dir + "/notes.png"));
    }

    // Files and Devices are the same kind of view as Focus: godeep sends
    // QML, and a click moves the listing.
    void filesAndDevicesViewsLoad()
    {
        Daemon daemon;
        if (QTest::currentTestFailed())
            return;
        Backend backend(daemon.socketPath());
        backend.start("files");
        QTRY_VERIFY(backend.connected());
        ViewHost::setBackend(&backend);
        qmlRegisterType<ViewHost>("GoDeep", 1, 0, "GoDeepView");
        QQmlEngine engine;

        QQmlComponent files(&engine);
        files.setData("import QtQuick\nimport GoDeep 1.0\nGoDeepView { view: \"files\"; width: 600 }", QUrl("qrc:/test-files.qml"));
        std::unique_ptr<QObject> filesObj(files.create());
        QVERIFY2(filesObj, qPrintable(files.errorString()));
        auto *filesHost = qobject_cast<ViewHost *>(filesObj.get());
        QQuickItem *where = nullptr;
        QTRY_VERIFY_WITH_TIMEOUT((where = filesHost->findChild<QQuickItem *>("where")) != nullptr, 10000);
        QCOMPARE(filesHost->error(), QString());
        QCOMPARE(where->property("text").toString(), QString("volumes"));
        QVERIFY(filesHost->findChild<QQuickItem *>("volumes"));
        QVERIFY(filesHost->findChild<QQuickItem *>("path"));
        QQuickItem *entry = nullptr;
        const auto rows = filesHost->findChildren<QQuickItem *>();
        for (QQuickItem *item : rows) {
            if (item->objectName().startsWith("e_")) {
                entry = item;
                break;
            }
        }
        QVERIFY(entry);
        const QString id = entry->objectName();
        filesHost->input(id, "click", "");
        QTRY_VERIFY_WITH_TIMEOUT(filesHost->findChild<QQuickItem *>("where")
                                     && filesHost->findChild<QQuickItem *>("where")->property("text").toString() != QString("volumes"),
                                 10000);
        QCOMPARE(filesHost->error(), QString());
        filesHost->input("volumes", "click", "");
        QTRY_VERIFY_WITH_TIMEOUT(filesHost->findChild<QQuickItem *>("where")
                                     && filesHost->findChild<QQuickItem *>("where")->property("text").toString() == QString("volumes"),
                                 10000);

        QQmlComponent devices(&engine);
        devices.setData("import QtQuick\nimport GoDeep 1.0\nGoDeepView { view: \"devices\"; width: 600 }", QUrl("qrc:/test-devices.qml"));
        std::unique_ptr<QObject> devicesObj(devices.create());
        QVERIFY2(devicesObj, qPrintable(devices.errorString()));
        auto *devicesHost = qobject_cast<ViewHost *>(devicesObj.get());
        QTRY_VERIFY_WITH_TIMEOUT(devicesHost->findChild<QQuickItem *>("devices") != nullptr, 10000);
        QVERIFY(devicesHost->findChild<QQuickItem *>("ports"));
        QVERIFY(devicesHost->findChild<QQuickItem *>("features"));
        QCOMPARE(devicesHost->error(), QString());
    }

    void clientCallsAndStreams()
    {
        Daemon daemon;
        if (QTest::currentTestFailed())
            return;
        HostIpcClient client;
        // On a Unix socket, connected() can fire inside connectTo(), before
        // a wait() would start listening.
        QSignalSpy connected(&client, &HostIpcClient::connected);
        client.connectTo(daemon.socketPath());
        QTRY_COMPARE(connected.count(), 1);

        bool called = false;
        client.call("daemon.ping", {}, this, [&](bool ok, const QJsonValue &result, const QString &) {
            called = true;
            QVERIFY(ok);
            QCOMPARE(result.toObject().value("host_pid").toInt(), int(daemon.process.processId()));
        });
        QTRY_VERIFY(called);

        IpcStream *stream = client.openStream("exec.run", QJsonObject{{"cmd", "echo hello world"}});
        QCOMPARE(stream->id() % 2, 1u); // client streams are odd
        QByteArray out;
        bool closed = false;
        connect(stream, &IpcStream::data, this, [&](const QByteArray &c) { out += c; });
        connect(stream, &IpcStream::closed, this, [&] { closed = true; });
        bool exited = false;
        connect(stream, &IpcStream::response, this, [&](bool ok, const QJsonValue &r, const QString &) {
            exited = ok && r.toObject().contains("exit_code");
        });
        QTRY_VERIFY(exited || closed);
        QVERIFY(out.contains("hello world"));

        QString err;
        client.call("nope", {}, this, [&](bool ok, const QJsonValue &, const QString &e) { QVERIFY(!ok); err = e; });
        QTRY_VERIFY(err.contains("unknown method"));
    }

    // focus.action takes a pasted list; good sites are added, bad ones
    // reported. Throwaway .example sites, removed again.
    void focusBlocksAPastedList()
    {
        Daemon daemon;
        if (QTest::currentTestFailed())
            return;
        HostIpcClient client;
        QSignalSpy connected(&client, &HostIpcClient::connected);
        client.connectTo(daemon.socketPath());
        QTRY_COMPARE(connected.count(), 1);

        bool active = true, got = false;
        client.call("focus.status", {}, this, [&](bool ok, const QJsonValue &r, const QString &) {
            got = ok;
            active = r.toObject().value("active").toBool();
        });
        QTRY_VERIFY(got);
        if (active)
            QSKIP("a focus block is running");

        QJsonObject result;
        got = false;
        const QJsonObject p{{"action", "block"}, {"hosts", QJsonArray{"godeep-check-a.example, https://www.godeep-check-b.example/x localhost"}}};
        client.call("focus.action", p, this, [&](bool ok, const QJsonValue &r, const QString &) {
            got = ok;
            result = r.toObject();
        });
        QTRY_VERIFY(got);
        QCOMPARE(result.value("changed").toArray(), (QJsonArray{"godeep-check-a.example", "www.godeep-check-b.example"}));
        QCOMPARE(result.value("rejected").toArray().size(), 1);
        QVERIFY(Backend::focusSummary("block", result).startsWith("Blocked godeep-check-a.example, www.godeep-check-b.example · refused localhost"));

        got = false;
        client.call("focus.action", QJsonObject{{"action", "unblock"}, {"hosts", QJsonArray{"godeep-check-a.example www.godeep-check-b.example"}}},
                    this, [&](bool ok, const QJsonValue &, const QString &) { got = ok; });
        QTRY_VERIFY(got);

        got = false;
        QString presets;
        client.call("ui.target", QJsonObject{{"target", Backend::uiTarget()}}, this, [&](bool ok, const QJsonValue &r, const QString &) {
            got = ok;
            presets = r.toObject().value("fields").toObject().value("focus_presets").toString();
        });
        QTRY_VERIFY(got);
        QVERIFY(presets.startsWith("cnn.com,"));
    }

    void focusIsAPage()
    {
        QVERIFY(Backend::isPage("focus"));
        QVERIFY(Backend::isPage("files"));
        QVERIFY(Backend::isPage("devices"));
        QCOMPARE(Backend::formatUptime(0), QString("0s"));
        QCOMPARE(Backend::formatUptime(90 * 1000), QString("1m 30s"));
        QCOMPARE(Backend::formatUptime(2 * 3600 * 1000), QString("2h 0m"));
        QCOMPARE(Backend::formatBytes(512), QString("512 B"));
        QCOMPARE(Backend::formatBytes(1536), QString("1.5 KiB"));
        QVERIFY(Backend::uiTarget().startsWith("linux_"));
    }

    void callFailsWhenNotConnected()
    {
        HostIpcClient client;
        QString err;
        client.call("daemon.ping", {}, this, [&](bool ok, const QJsonValue &, const QString &e) { QVERIFY(!ok); err = e; });
        QTRY_VERIFY(!err.isEmpty());
    }

    void cleanOutputStripsEscapes()
    {
        QCOMPARE(ShellSession::cleanOutput({}, "\x1b[1;32mok\x1b[0m\r\n"), QString("ok\n"));
        QCOMPARE(ShellSession::cleanOutput("abc", "\b\bX"), QString("aX"));
        QCOMPARE(ShellSession::cleanOutput({}, "\x1b]0;title\x07" "done"), QString("done"));
        QCOMPARE(ShellSession::cleanOutput("line\n", "\b"), QString("line\n"));
    }

    void shellHistory()
    {
        HostIpcClient client;
        ShellSession shell(&client, 1);
        shell.sendLine("ps");
        shell.sendLine("ls");
        shell.sendLine("ls");
        QCOMPARE(shell.previous(), QString("ls"));
        QCOMPARE(shell.previous(), QString("ps"));
        QCOMPARE(shell.previous(), QString("ps"));
        QCOMPARE(shell.next(), QString("ls"));
        QCOMPARE(shell.next(), QString());
    }

    void daemonExecutablePrefersEnv()
    {
        qputenv("GODEEP_BIN", "/opt/godeep/godeep");
        QCOMPARE(DaemonLauncher::daemonExecutable("/nowhere"), QString("/opt/godeep/godeep"));
        qunsetenv("GODEEP_BIN");
        QTemporaryDir dir;
        QFile sibling(dir.filePath("godeep"));
        QVERIFY(sibling.open(QIODevice::WriteOnly));
        sibling.close();
        sibling.setPermissions(QFile::ReadOwner | QFile::ExeOwner);
        QCOMPARE(DaemonLauncher::daemonExecutable(dir.path()), dir.filePath("godeep"));
    }

    void backendConnectsToRunningDaemon()
    {
        Daemon daemon;
        if (QTest::currentTestFailed())
            return;
        Backend backend(daemon.socketPath());
        backend.start("procs");
        QCOMPARE(backend.page(), QString("procs"));
        QTRY_VERIFY(backend.connected());
        QVERIFY(backend.windowWanted());
        QCOMPARE(backend.ping().value("host_pid").toInt(), int(daemon.process.processId()));
        QCOMPARE(backend.shells().size(), 1);
        auto *shell = qobject_cast<ShellSession *>(backend.shells().first());
        QTRY_VERIFY(shell->pid() > 0);
        shell->sendLine("echo from-the-shell-page");
        QTRY_VERIFY(shell->transcript().contains("from-the-shell-page\n"));
        QTRY_VERIFY(backend.catalog().value("commands").toList().size() > 10);
        QTRY_VERIFY(backend.kernelLog().contains("hostipc: listening"));
        QTRY_VERIFY(backend.vitals().size() >= 5);
        backend.refreshGoroutines(shell->pid());
        QTRY_VERIFY(backend.goroutines().size() > 0);
        QVERIFY(backend.goroutines().first().toMap().contains("function"));
        backend.setPage("nonsense");
        QCOMPARE(backend.page(), QString("procs"));
    }

    // The notch band (safearea.h, the same rule as banquetframe's
    // notch.go): the 16-inch MacBook Pro's 74 rows at scale 2 are 37 px.
    void safeAreaClearsTheNotch()
    {
        const auto json = [](const char *s) { return QJsonDocument::fromJson(s).array(); };
        const QJsonArray mons = json(R"([{"id":0,"name":"eDP-1","y":0,"scale":2},{"id":1,"name":"DP-1","y":-1080,"scale":1}])");
        const QJsonArray wins = json(R"([
            {"pid":10,"title":"GoDeep","at":[874,12],"monitor":0,"mapped":true},
            {"pid":10,"title":"Help","at":[874,600],"monitor":0,"mapped":true},
            {"pid":11,"title":"","at":[0,0],"monitor":0,"mapped":true},
            {"pid":13,"title":"","at":[0,-1080],"monitor":1,"mapped":true}])");
        QCOMPARE(SafeArea::topOf(74, -1, mons, wins, 10, "GoDeep"), 25.0); // tiled, 12 px of gaps
        QCOMPARE(SafeArea::topOf(74, -1, mons, wins, 10, "Help"), 0.0);
        QCOMPARE(SafeArea::topOf(74, -1, mons, wins, 11, ""), 37.0); // fullscreen
        QCOMPARE(SafeArea::topOf(74, -1, mons, wins, 13, ""), 0.0); // another monitor
        QCOMPARE(SafeArea::topOf(0, -1, mons, wins, 11, ""), 0.0); // the rows are hidden
        QCOMPARE(SafeArea::topOf(0, 30, mons, wins, 10, "GoDeep"), 18.0); // GODEEP_NOTCH_HEIGHT
        QCOMPARE(SafeArea::topOf(74, -1, mons, wins, 99, ""), 0.0);
    }

    void themeFallsBack()
    {
        QTemporaryDir dir;
        Theme theme(dir.path());
        QCOMPARE(theme.accent(), QString("#FFD60A"));
        QCOMPARE(theme.accentForeground(), QString("black"));
        QVERIFY(!theme.mono().isEmpty());
    }

    void translatorFollowsTheLanguageFile()
    {
        QTemporaryDir dir;
        write(dir.path() + "/language", "da\n");
        Translator translator(dir.path() + "/language", ":/i18n");
        QCOMPARE(translator.language(), QString("da"));
    }

private:
    static void write(const QString &path, const QByteArray &contents)
    {
        QFile file(path);
        QVERIFY(file.open(QIODevice::WriteOnly));
        file.write(contents);
    }
};

QTEST_MAIN(GodeepUiTests)
#include "godeep_ui_tests.moc"
