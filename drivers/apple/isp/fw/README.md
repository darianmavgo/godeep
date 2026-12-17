# Camera calibration

`isp_*.dat` are Apple's calibration setfiles for the camera sensors
(`isp_1921_01XX.dat` for this Mac's IMX558). `make native` copies them from
`/lib/firmware/apple/` on Omarchy (Asahi's installer took them from macOS).
They are never committed; without them the camera works uncalibrated.
