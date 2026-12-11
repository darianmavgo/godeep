QT += core gui qml quick quickcontrols2 network testlib
CONFIG += c++17 testcase
TARGET = godeep_ui_tests
TEMPLATE = app

INCLUDEPATH += ../src

include(../protobuf.pri)

HEADERS += ../src/hostipcclient.h ../src/shellsession.h ../src/daemonlauncher.h ../src/backend.h ../src/theme.h ../src/translator.h ../src/viewhost.h ../src/safearea.h
SOURCES += godeep_ui_tests.cpp ../src/hostipcclient.cpp ../src/shellsession.cpp ../src/daemonlauncher.cpp ../src/backend.cpp ../src/theme.cpp ../src/translator.cpp ../src/viewhost.cpp ../src/safearea.cpp
