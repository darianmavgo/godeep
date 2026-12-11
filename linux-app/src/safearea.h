#pragma once

// The notch band at the top of a MacBook's built-in screen, as it touches
// one window: the same rule as pkg/banquetframe/notch.go (read that for
// why). With appledrm.show_notch=Y the panel shows the rows beside the
// notch; the band is the device tree's apple,notch-height over the
// monitor's scale, and a window's top() is the part of it the window's top
// edge is above. The window's place comes from Hyprland's socket, as
// Wayland doesn't give it; elsewhere top() is 0. GODEEP_NOTCH_HEIGHT sets
// the band in logical pixels instead (0 turns it off).

#include <QJsonArray>
#include <QObject>
#include <QPointer>
#include <QTimer>

class QLocalSocket;
class QWindow;

class SafeArea : public QObject {
    Q_OBJECT
public:
    // The one watching window (several ViewHosts in it share it).
    static SafeArea *forWindow(QWindow *window);

    qreal top() const { return m_top; }

    // The rule itself, for tests: rows is the notch in panel pixels (0:
    // none), band a logical override (<0: none), monitors and clients
    // Hyprland's j/monitors and j/clients.
    static qreal topOf(int rows, qreal band, const QJsonArray &monitors, const QJsonArray &clients,
                       qint64 pid, const QString &title);

signals:
    void topChanged();

private:
    explicit SafeArea(QWindow *window);
    void refresh();
    void listen();

    QPointer<QWindow> m_window;
    QLocalSocket *m_events = nullptr;
    QTimer m_soon;
    qreal m_top = 0;
};
