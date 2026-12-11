#include "safearea.h"

#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QHash>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLocalSocket>
#include <QWindow>
#include <QtEndian>
#include <unistd.h>

static QString hyprSocket(const char *name) {
    const QByteArray sig = qgetenv("HYPRLAND_INSTANCE_SIGNATURE");
    if (sig.isEmpty())
        return {};
    QByteArray dir = qgetenv("XDG_RUNTIME_DIR");
    if (dir.isEmpty())
        dir = "/run/user/" + QByteArray::number(getuid());
    return QString::fromLocal8Bit(dir + "/hypr/" + sig + "/" + name);
}

// One request on Hyprland's socket: it answers and closes.
static QJsonArray hyprQuery(const QByteArray &cmd) {
    const QString path = hyprSocket(".socket.sock");
    if (path.isEmpty())
        return {};
    QLocalSocket s;
    s.connectToServer(path);
    if (!s.waitForConnected(500))
        return {};
    s.write(cmd);
    s.waitForBytesWritten(500);
    QByteArray out;
    while (s.state() == QLocalSocket::ConnectedState && s.waitForReadyRead(1000))
        out += s.readAll();
    out += s.readAll();
    return QJsonDocument::fromJson(out).array();
}

static bool paramOn(const QString &name) {
    QFile f("/sys/module/appledrm/parameters/" + name);
    return f.open(QIODevice::ReadOnly) && f.readAll().trimmed() == "Y";
}

// The notch in panel pixels when appledrm shows the rows beside it, else 0.
static int notchPanelRows() {
    if (!paramOn("show_notch") && !paramOn("t6030_show_notch"))
        return 0;
    const QDir soc("/proc/device-tree/soc");
    for (const QString &dcp : soc.entryList({"dcp@*"}, QDir::Dirs)) {
        QFile f(soc.filePath(dcp + "/apple,notch-height"));
        if (!f.open(QIODevice::ReadOnly))
            continue;
        const QByteArray b = f.readAll();
        if (b.size() == 4) {
            if (int n = int(qFromBigEndian<quint32>(b.constData())); n > 0)
                return n;
        }
    }
    return 0;
}

static qreal envBand() {
    bool ok = false;
    const qreal v = qEnvironmentVariable("GODEEP_NOTCH_HEIGHT").toDouble(&ok);
    return ok && v >= 0 ? v : -1;
}

static bool builtIn(const QString &name) {
    return name.startsWith("eDP") || name.startsWith("LVDS") || name.startsWith("DSI");
}

qreal SafeArea::topOf(int rows, qreal band, const QJsonArray &monitors, const QJsonArray &clients,
                      qint64 pid, const QString &title) {
    QJsonObject w;
    for (const QJsonValue &v : clients) {
        const QJsonObject c = v.toObject();
        if (c.value("pid").toInteger() != pid || !c.value("mapped").toBool())
            continue;
        if (w.isEmpty() || c.value("title").toString() == title)
            w = c;
    }
    if (w.isEmpty())
        return 0;
    for (const QJsonValue &v : monitors) {
        const QJsonObject m = v.toObject();
        if (m.value("id").toInt() != w.value("monitor").toInt() || !builtIn(m.value("name").toString()))
            continue;
        qreal b = band;
        if (b < 0) {
            const qreal scale = m.value("scale").toDouble();
            if (rows <= 0 || scale <= 0)
                return 0;
            b = rows / scale;
        }
        const int y = w.value("at").toArray().at(1).toInt() - m.value("y").toInt();
        return qMax<qreal>(0, b - y);
    }
    return 0;
}

SafeArea *SafeArea::forWindow(QWindow *window) {
    static QHash<QWindow *, QPointer<SafeArea>> all;
    if (!window)
        return nullptr;
    QPointer<SafeArea> &s = all[window];
    if (!s)
        s = new SafeArea(window);
    return s;
}

SafeArea::SafeArea(QWindow *window) : QObject(window), m_window(window) {
    m_soon.setSingleShot(true);
    m_soon.setInterval(30);
    connect(&m_soon, &QTimer::timeout, this, &SafeArea::refresh);
    // A resize has no Hyprland event; a re-tile, a move or fullscreen do.
    connect(window, &QWindow::widthChanged, &m_soon, qOverload<>(&QTimer::start));
    connect(window, &QWindow::heightChanged, &m_soon, qOverload<>(&QTimer::start));
    connect(window, &QWindow::visibleChanged, &m_soon, qOverload<>(&QTimer::start));
    connect(window, &QWindow::windowTitleChanged, &m_soon, qOverload<>(&QTimer::start));
    listen();
    m_soon.start();
}

void SafeArea::listen() {
    const QString path = hyprSocket(".socket2.sock");
    if (path.isEmpty())
        return;
    m_events = new QLocalSocket(this);
    connect(m_events, &QLocalSocket::readyRead, this, [this] {
        while (m_events->canReadLine()) {
            const QByteArray line = m_events->readLine();
            QByteArray name = line.left(line.indexOf(">>"));
            if (name.endsWith("v2"))
                name.chop(2);
            static const QList<QByteArray> geometry{"openwindow", "closewindow", "movewindow",
                                                    "changefloatingmode", "fullscreen", "workspace",
                                                    "activewindow", "monitoradded", "monitorremoved",
                                                    "configreloaded"};
            if (geometry.contains(name))
                m_soon.start();
        }
    });
    m_events->connectToServer(path);
}

void SafeArea::refresh() {
    if (!m_window)
        return;
    const qreal band = envBand();
    const int rows = band < 0 ? notchPanelRows() : 0;
    qreal top = 0;
    if (band > 0 || rows > 0)
        top = topOf(rows, band, hyprQuery("j/monitors"), hyprQuery("j/clients"),
                    QCoreApplication::applicationPid(), m_window->title());
    if (qFuzzyCompare(top + 1, m_top + 1))
        return;
    m_top = top;
    emit topChanged();
}
