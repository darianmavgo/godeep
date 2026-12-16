# Light sensor calibration

`als-cal.bin` is this Mac's own factory calibration of the ambient light
sensor. `make native` copies it from `/lib/firmware/apple/aop-als-cal.bin` on
Omarchy (Asahi's installer took it from macOS). It is never committed;
`make firmware` keeps a copy in godeep.db. Without it the image builds, and
the light sensor starts uncalibrated.
