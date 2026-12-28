package content

import (
	"godeep/board/computer"
	"godeep/kernel/font"
	"godeep/kernel/gpu"

	"github.com/darianmavgo/gomium/web/css"
	raster "github.com/darianmavgo/gomium/web/raster"
)

func init() {
	css.SystemColor = computer.Color
	raster.DefaultMonoTTF = font.DefaultTTF
	raster.ParallelStrips = gpu.ParallelStrips
}
