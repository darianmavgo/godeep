#pragma once

// GoDeepView: shows one of godeep's views (ui.view, pkg/uiview). godeep
// renders the view as QML (qml/template) and sends it once whole, then
// patches to components by objectName; this item creates the components,
// sets the patched properties in place, and sends what the person does
// back with ui.input. It knows nothing of what any view means.

#include <QJsonObject>
#include <QList>
#include <QPointer>
#include <QQuickItem>
#include <functional>

class Backend;
class IpcStream;
class QQmlContext;

class ViewHost : public QQuickItem {
    Q_OBJECT
    Q_PROPERTY(QString view READ view WRITE setView NOTIFY viewChanged)
    // The view couldn't be rendered or loaded (empty when it is fine).
    Q_PROPERTY(QString error READ error NOTIFY errorChanged)
    // fill: the view takes the item's whole height (a full-window view in
    // the Banquet bar frame) instead of its own implicit height.
    Q_PROPERTY(bool fill READ fill WRITE setFill NOTIFY fillChanged)
    // safeTop: the part of the notch band (safearea.h) this item's top is
    // in, in pixels; the frame's bar grows by it (godeep.safeTop in
    // pkg/banquetframe/qml/frame.qml). 0 away from the notch.
    Q_PROPERTY(qreal safeTop READ safeTop NOTIFY safeTopChanged)

public:
    explicit ViewHost(QQuickItem *parent = nullptr);
    ~ViewHost() override;

    static void setBackend(Backend *backend);

    QString view() const { return m_view; }
    void setView(const QString &view);
    QString error() const { return m_error; }
    bool fill() const { return m_fill; }
    void setFill(bool fill);
    qreal safeTop() const { return m_safeTop; }

    // Called by the view's own QML (godeep.input(objectName, "click", "")).
    // A click carries the view's text fields as {objectName: text} when
    // value is empty, so godeep reads a form without a round trip.
    Q_INVOKABLE void input(const QString &id, const QString &event, const QString &value);

signals:
    void viewChanged();
    void errorChanged();
    void fillChanged();
    void safeTopChanged();

protected:
    void componentComplete() override;
    void geometryChange(const QRectF &newGeometry, const QRectF &oldGeometry) override;
    void itemChange(ItemChange change, const ItemChangeData &data) override;

private:
    void open();
    void onFrame(const QByteArray &chunk);
    // Frames become ops (full, set, replace) applied in order; making a
    // component may finish later (Qt loads some imports asynchronously),
    // and the ops after it wait.
    void pump();
    bool apply(const QJsonObject &op);
    void create(const QString &markup, QQuickItem *parent, std::function<void(QQuickItem *)> done);
    void setError(const QString &error);
    void layoutRoot();
    QString formJson() const;
    void updateSafeTop();

    QString m_view;
    QString m_error;
    QString m_imports; // the document's import lines, for replaced parts
    QPointer<IpcStream> m_stream;
    QPointer<QQuickItem> m_root;
    QQmlContext *m_context = nullptr;
    QList<QJsonObject> m_ops;
    bool m_busy = false;
    bool m_fill = false;
    qreal m_safeTop = 0;
    QMetaObject::Connection m_safeArea;
};
