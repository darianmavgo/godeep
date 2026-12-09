# libprotobuf, the same major version that generated src/hostipc.pb.cc
# (protoc 36). pkg-config name: protobuf.
CONFIG += link_pkgconfig
PKGCONFIG += protobuf
DEFINES += PROTOBUF_USE_DLLS

SOURCES += $$PWD/src/pbjson.cpp $$PWD/src/hostipc.pb.cc
HEADERS += $$PWD/src/pbjson.h
