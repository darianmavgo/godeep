QT += core gui qml quick quickcontrols2 network

CONFIG += c++17 release
TARGET = godeep-ui
TEMPLATE = app

include(protobuf.pri)

HEADERS += \
    src/backend.h \
    src/daemonlauncher.h \
    src/hostipcclient.h \
    src/shellsession.h \
    src/theme.h \
    src/translator.h \
    src/safearea.h \
    src/viewhost.h

SOURCES += \
    src/main.cpp \
    src/backend.cpp \
    src/daemonlauncher.cpp \
    src/hostipcclient.cpp \
    src/shellsession.cpp \
    src/theme.cpp \
    src/translator.cpp \
    src/safearea.cpp \
    src/viewhost.cpp

RESOURCES += src/resources.qrc
