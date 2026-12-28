package gomium

import (
	"godeep/board/computer"
	"godeep/board/speakers"
	"godeep/kernel/font"
	"godeep/kernel/gpu"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/css"
	raster "github.com/darianmavgo/gomium/web/raster"
)

func init() {
	css.SystemColor = computer.Color
	raster.DefaultMonoTTF = font.DefaultTTF
	raster.ParallelStrips = gpu.ParallelStrips
	content.DeviceSampleRate = speakers.DeviceRate
}
