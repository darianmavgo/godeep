#include "shellsession.h"

#include "hostipcclient.h"

#include <QJsonArray>
#include <QJsonObject>

// The transcript keeps the most recent output; a long-running `dmesg -f` in
// a shell shouldn't grow the window's memory without bound.
static constexpr int TranscriptLimit = 256000;
static constexpr int TranscriptKeep = 200000;

ShellSession::ShellSession(HostIpcClient *client, int number, QObject *parent)
    : QObject(parent), m_client(client), m_number(number) {
    // Echo off: the input field shows what is typed, so the shell shouldn't
    // print it a second time.
    m_stream = m_client->openStream("tty.open", QJsonObject{{"cols", 120}, {"rows", 40}, {"echo", false}});
    connect(m_stream, &IpcStream::response, this, [this](bool ok, const QJsonValue &result, const QString &error) {
        if (!ok) {
            append(tr("Could not open a shell: %1").arg(error) + "\n");
            return;
        }
        m_pid = result.toObject().value("pid").toInt();
        emit changed();
    });
    connect(m_stream, &IpcStream::data, this, [this](const QByteArray &chunk) { append(QString::fromUtf8(chunk)); });
    connect(m_stream, &IpcStream::closed, this, [this] {
        m_exited = true;
        emit changed();
    });
}

QString ShellSession::title() const {
    if (m_exited)
        return tr("sh #%1 (exited)").arg(m_number);
    if (m_pid == 0)
        return tr("sh #%1").arg(m_number);
    return tr("sh #%1 (pid %2)").arg(m_number).arg(m_pid);
}

void ShellSession::sendLine(const QString &line) {
    if (!line.trimmed().isEmpty() && (m_history.isEmpty() || m_history.last() != line))
        m_history.append(line);
    m_historyIndex = m_history.size();
    if (!m_stream || m_exited)
        return;
    // Echo is off in the shell, so the transcript shows the command here,
    // after the prompt the shell already printed.
    append(line + "\n");
    m_stream->write((line + "\n").toUtf8());
}

void ShellSession::interrupt() {
    if (m_stream)
        m_stream->write(QByteArray(1, '\x03'));
}

void ShellSession::clear() {
    m_transcript.clear();
    emit transcriptChanged();
}

void ShellSession::resize(int cols, int rows) {
    if (m_stream && cols > 0 && rows > 0)
        m_stream->resize(cols, rows);
}

QString ShellSession::previous() {
    if (m_history.isEmpty())
        return {};
    if (m_historyIndex > 0)
        --m_historyIndex;
    return m_history.at(m_historyIndex);
}

QString ShellSession::next() {
    if (m_historyIndex < m_history.size() - 1)
        return m_history.at(++m_historyIndex);
    m_historyIndex = m_history.size();
    return {};
}

void ShellSession::complete(const QString &line) {
    m_client->call("tty.complete", QJsonObject{{"line", line}}, this, [this, line](bool ok, const QJsonValue &result, const QString &) {
        if (!ok)
            return;
        const QJsonObject r = result.toObject();
        const int start = qBound(0, r.value("start").toInt(), int(line.size()));
        const QJsonArray candidates = r.value("candidates").toArray();
        if (candidates.size() == 1) {
            emit completed(line.left(start) + candidates.at(0).toString());
        } else if (candidates.size() > 1) {
            QStringList names;
            for (const auto &c : candidates)
                names << c.toString();
            append("\n" + names.join("  ") + "\n");
        }
    });
}

void ShellSession::close() {
    if (m_stream)
        m_stream->cancel();
}

void ShellSession::append(const QString &text) {
    m_transcript = cleanOutput(m_transcript, text);
    if (m_transcript.size() > TranscriptLimit)
        m_transcript.remove(0, m_transcript.size() - TranscriptKeep);
    emit transcriptChanged();
}

QString ShellSession::cleanOutput(const QString &existing, const QString &chunk) {
    QString out = existing;
    for (qsizetype i = 0; i < chunk.size(); ++i) {
        const QChar c = chunk.at(i);
        if (c == QChar(0x1b) && i + 1 < chunk.size()) {
            const QChar kind = chunk.at(i + 1);
            if (kind == '[') { // CSI: parameters, then one final byte in @..~
                i += 2;
                while (i < chunk.size() && !(chunk.at(i).unicode() >= 0x40 && chunk.at(i).unicode() <= 0x7e))
                    ++i;
            } else if (kind == ']') { // OSC: up to BEL or ESC backslash
                i += 2;
                while (i < chunk.size() && chunk.at(i) != QChar(0x07) &&
                       !(chunk.at(i) == QChar(0x1b) && i + 1 < chunk.size() && chunk.at(i + 1) == '\\'))
                    ++i;
                if (i < chunk.size() && chunk.at(i) == QChar(0x1b))
                    ++i;
            } else {
                ++i; // a two-byte escape
            }
            continue;
        }
        if (c == '\b') {
            if (!out.isEmpty() && out.back() != '\n')
                out.chop(1);
            continue;
        }
        if (c == '\r' || c == QChar(0x07))
            continue;
        out.append(c);
    }
    return out;
}
