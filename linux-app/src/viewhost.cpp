#include "viewhost.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlEngine>
#include <QQmlProperty>
#include <QRegularExpression>

#include "backend.h"
#include "hostipcclient.h"
#include "pbjson.h"
#include "safearea.h"

#include <QQuickWindow>

static QPointer<Backend> g_backend;

void ViewHost::setBackend(Backend *backend) { g_backend = backend; }

ViewHost::ViewHost(QQuickItem *parent) : QQuickItem(parent) {}

ViewHost::~ViewHost() {
    if (m_stream)
        m_stream->cancel();
}

void ViewHost::setView(const QString &view) {
    if (view == m_view)
        return;
    m_view = view;
    emit viewChanged();
    if (isComponentComplete())
        open();
}

void ViewHost::componentComplete() {
    QQuickItem::componentComplete();
    if (g_backend)
        connect(g_backend, &Backend::statusChanged, this, [this] {
            if (g_backend->connected() && !m_stream)
                open();
        });
    open();
}

void ViewHost::geometryChange(const QRectF &n, const QRectF &o) {
    QQuickItem::geometryChange(n, o);
    layoutRoot();
    updateSafeTop();
}

void ViewHost::itemChange(ItemChange change, const ItemChangeData &data) {
    QQuickItem::itemChange(change, data);
    if (change != ItemSceneChange)
        return;
    disconnect(m_safeArea);
    if (SafeArea *area = SafeArea::forWindow(data.window))
        m_safeArea = connect(area, &SafeArea::topChanged, this, &ViewHost::updateSafeTop);
    updateSafeTop();
}

void ViewHost::updateSafeTop() {
    SafeArea *area = SafeArea::forWindow(window());
    const qreal top = area ? qMax<qreal>(0, area->top() - mapToScene(QPointF(0, 0)).y()) : 0;
    if (qFuzzyCompare(top + 1, m_safeTop + 1))
        return;
    m_safeTop = top;
    emit safeTopChanged();
}

void ViewHost::layoutRoot() {
    if (!m_root)
        return;
    m_root->setWidth(width());
    if (m_fill)
        m_root->setHeight(height());
}

void ViewHost::setFill(bool fill) {
    if (fill == m_fill)
        return;
    m_fill = fill;
    emit fillChanged();
    layoutRoot();
}

void ViewHost::setError(const QString &error) {
    if (error == m_error)
        return;
    m_error = error;
    if (!error.isEmpty())
        qWarning("GoDeepView %s: %s", qPrintable(m_view), qPrintable(error));
    emit errorChanged();
}

void ViewHost::open() {
    if (m_stream) {
        m_stream->cancel();
        m_stream = nullptr;
    }
    if (m_view.isEmpty() || !g_backend || !g_backend->connected())
        return;
    m_stream = g_backend->client()->openStream("ui.view", QJsonObject{{"view", m_view}, {"format", "qml"}});
    connect(m_stream, &IpcStream::response, this, [this](bool ok, const QJsonValue &, const QString &err) {
        if (!ok)
            setError(err);
    });
    connect(m_stream, &IpcStream::data, this, &ViewHost::onFrame);
    connect(m_stream, &IpcStream::closed, this, [this] { m_stream = nullptr; });
}

// The import lines of a whole document, kept to compile replaced parts.
static QString importsOf(const QString &markup) {
    QStringList out;
    for (const QString &line : markup.split('\n')) {
        const QString t = line.trimmed();
        if (t.startsWith("import ") || t.startsWith("pragma "))
            out << t;
    }
    return out.join('\n') + '\n';
}

void ViewHost::create(const QString &markup, QQuickItem *parent, std::function<void(QQuickItem *)> done) {
    QQmlEngine *engine = qmlEngine(this);
    if (!engine) {
        done(nullptr);
        return;
    }
    if (!m_context) {
        m_context = new QQmlContext(engine->rootContext(), this);
        m_context->setContextProperty("godeep", this);
    }
    auto *component = new QQmlComponent(engine, this);
    QPointer<QQuickItem> into(parent);
    auto finish = [this, component, into, done] {
        QQuickItem *item = nullptr;
        if (component->isError()) {
            setError(component->errorString());
        } else if (into) {
            QObject *obj = component->create(m_context);
            item = qobject_cast<QQuickItem *>(obj);
            if (!item) {
                delete obj;
                setError(obj ? QStringLiteral("view %1: the root is not an Item").arg(m_view) : component->errorString());
            } else {
                item->setParent(into);
                item->setParentItem(into);
            }
        }
        component->deleteLater();
        done(item);
    };
    component->setData(markup.toUtf8(), QUrl(QStringLiteral("qrc:/godeep-views/%1.qml").arg(m_view)));
    if (component->isLoading())
        connect(component, &QQmlComponent::statusChanged, this, [component, finish](QQmlComponent::Status st) {
            if (st != QQmlComponent::Loading && !component->property("godeepDone").toBool()) {
                component->setProperty("godeepDone", true);
                finish();
            }
        });
    else
        finish();
}

static QQuickItem *findById(QQuickItem *root, const QString &id) {
    if (!root)
        return nullptr;
    if (root->objectName() == id)
        return root;
    return root->findChild<QQuickItem *>(id, Qt::FindChildrenRecursively);
}

void ViewHost::onFrame(const QByteArray &chunk) {
    const QJsonObject f = hostipc::decodeData(QStringLiteral("ui.view"), chunk).toObject();
    if (f.isEmpty())
        return;
    if (!f.value("error").toString().isEmpty()) {
        setError(f.value("error").toString());
        return;
    }
    if (f.value("full").toBool()) {
        m_ops.clear(); // a whole document makes any older op moot
        m_ops.append(QJsonObject{{"op", "full"}, {"markup", f.value("markup")}});
    } else {
        for (const QJsonValue &p : f.value("patches").toArray())
            m_ops.append(p.toObject());
    }
    pump();
}

void ViewHost::pump() {
    while (!m_busy && !m_ops.isEmpty()) {
        if (!apply(m_ops.takeFirst())) {
            m_ops.clear();
            open(); // out of step: start again from a whole document
            return;
        }
    }
}

// apply does one op; false means the page is out of step with godeep.
bool ViewHost::apply(const QJsonObject &p) {
    const QString op = p.value("op").toString();
    if (op == "full") {
        const QString markup = p.value("markup").toString();
        m_imports = importsOf(markup);
        m_busy = true;
        create(markup, this, [this](QQuickItem *item) {
            m_busy = false;
            if (!item)
                return;
            if (m_root)
                m_root->deleteLater();
            m_root = item;
            layoutRoot();
            connect(item, &QQuickItem::implicitHeightChanged, this,
                    [this, item] { setImplicitHeight(item->implicitHeight()); });
            setImplicitHeight(item->implicitHeight());
            setError({});
            pump();
        });
        return true;
    }
    QQuickItem *target = findById(m_root, p.value("id").toString());
    if (!target)
        return false;
    if (op == "set") {
        // The value is a JSON literal (what qml/template writes for data).
        const QJsonDocument doc = QJsonDocument::fromJson("[" + p.value("value").toString().toUtf8() + "]");
        QQmlProperty prop(target, p.value("prop").toString(), qmlContext(target));
        return !doc.isNull() && prop.write(doc.array().at(0).toVariant());
    }
    if (op == "replace") {
        QPointer<QQuickItem> old(target);
        m_busy = true;
        create(m_imports + p.value("markup").toString(), target->parentItem(), [this, old](QQuickItem *made) {
            m_busy = false;
            if (!made || !old) {
                m_ops.clear();
                open();
                return;
            }
            made->stackAfter(old); // keep its place in a layout
            if (old == m_root) {
                m_root = made;
                layoutRoot();
            }
            old->setParentItem(nullptr);
            old->deleteLater();
            pump();
        });
        return true;
    }
    return false;
}

QString ViewHost::formJson() const {
    QJsonObject form;
    if (m_root) {
        for (QQuickItem *item : m_root->findChildren<QQuickItem *>()) {
            if (!item->objectName().isEmpty() && item->inherits("QQuickTextInput"))
                form.insert(item->objectName(), item->property("text").toString());
        }
    }
    return QString::fromUtf8(QJsonDocument(form).toJson(QJsonDocument::Compact));
}

void ViewHost::input(const QString &id, const QString &event, const QString &value) {
    if (!g_backend || !g_backend->connected())
        return;
    const QString v = (event == "click" && value.isEmpty()) ? formJson() : value;
    const QJsonObject params{{"view", m_view}, {"id", id}, {"event", event}, {"value", v}};
    g_backend->client()->call("ui.input", params, this, [this](bool ok, const QJsonValue &, const QString &err) {
        setError(ok ? QString() : err); // the note itself comes back in the view
    });
}
