//go:build windows

package winapp

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// BackBuffer 实现零闪烁、零泄漏的 GDI 离屏双缓冲。
// 仅在窗口客户区尺寸变化时重建位图，并在 Destroy 时严格恢复并释放全部 GDI 句柄。
type BackBuffer struct {
	memDC  uintptr
	bmp    uintptr
	oldBmp uintptr
	width  int32
	height int32
}

// Ensure 确保离屏缓冲与当前客户区宽高一致，返回可绘制的 memDC。
func (b *BackBuffer) Ensure(targetDC uintptr, w, h int32) uintptr {
	if w <= 0 || h <= 0 {
		return 0
	}
	if b.memDC != 0 && b.bmp != 0 && b.width == w && b.height == h {
		return b.memDC
	}
	b.Destroy()

	memDC, _, _ := procCreateCompatibleDC.Call(targetDC)
	if memDC == 0 {
		return 0
	}
	bmp, _, _ := procCreateCompatibleBitmap.Call(targetDC, uintptr(w), uintptr(h))
	if bmp == 0 {
		_, _, _ = procDeleteDC.Call(memDC)
		return 0
	}
	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)
	b.memDC = memDC
	b.bmp = bmp
	b.oldBmp = oldBmp
	b.width = w
	b.height = h
	return b.memDC
}

// Present 将离屏缓冲整帧 BitBlt 到窗口 DC。
func (b *BackBuffer) Present(targetDC uintptr) {
	if b.memDC == 0 || targetDC == 0 || b.width <= 0 || b.height <= 0 {
		return
	}
	_, _, _ = procBitBlt.Call(
		targetDC, 0, 0, uintptr(b.width), uintptr(b.height),
		b.memDC, 0, 0, SRCCOPY,
	)
}

// BlitSlice 将离屏缓冲中的指定切片区域 BitBlt 到目标 DC。
func (b *BackBuffer) BlitSlice(targetDC uintptr, dstX, dstY, w, h, srcX, srcY int32) {
	if b == nil || b.memDC == 0 || targetDC == 0 || w <= 0 || h <= 0 {
		return
	}
	_, _, _ = procBitBlt.Call(
		targetDC, uintptr(dstX), uintptr(dstY), uintptr(w), uintptr(h),
		b.memDC, uintptr(srcX), uintptr(srcY), SRCCOPY,
	)
}

// Destroy 先恢复旧位图对象再释放位图与内存 DC，彻底防止 GDI 句柄泄漏。
func (b *BackBuffer) Destroy() {
	if b.memDC != 0 {
		if b.oldBmp != 0 {
			_, _, _ = procSelectObject.Call(b.memDC, b.oldBmp)
			b.oldBmp = 0
		}
		if b.bmp != 0 {
			_, _, _ = procDeleteObject.Call(b.bmp)
			b.bmp = 0
		}
		_, _, _ = procDeleteDC.Call(b.memDC)
		b.memDC = 0
	}
	b.width = 0
	b.height = 0
}

// FillRectColor 使用主题缓存画刷填充矩形。
func FillRectColor(hdc uintptr, theme *GDITheme, rc RECT, col uint32) {
	if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		return
	}
	br := theme.Brush(col)
	_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), br)
}

// DrawRectBorder 绘制无填充的直角边框。
func DrawRectBorder(hdc uintptr, theme *GDITheme, rc RECT, borderCol uint32, borderW int) {
	nullBr, _, _ := procGetStockObject.Call(NULL_BRUSH)
	pen := theme.Pen(borderCol, borderW)
	oldBr, _, _ := procSelectObject.Call(hdc, nullBr)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	_, _, _ = procRectangle.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right), uintptr(rc.Bottom))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
	_, _, _ = procSelectObject.Call(hdc, oldBr)
}

// DrawRoundRect 绘制带填充与可选描边的圆角矩形。
func DrawRoundRect(hdc uintptr, theme *GDITheme, rc RECT, radius int32, fillCol uint32, hasBorder bool, borderCol uint32, borderW int) {
	if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		return
	}
	br := theme.Brush(fillCol)
	var pen uintptr
	if hasBorder {
		pen = theme.Pen(borderCol, borderW)
	} else {
		pen, _, _ = procGetStockObject.Call(NULL_PEN)
	}
	oldBr, _, _ := procSelectObject.Call(hdc, br)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	dia := radius * 2
	_, _, _ = procRoundRect.Call(
		hdc,
		uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right), uintptr(rc.Bottom),
		uintptr(dia), uintptr(dia),
	)
	_, _, _ = procSelectObject.Call(hdc, oldPen)
	_, _, _ = procSelectObject.Call(hdc, oldBr)
}

// DrawLine 绘制直线。
func DrawLine(hdc uintptr, theme *GDITheme, x1, y1, x2, y2 int32, col uint32, width int) {
	pen := theme.Pen(col, width)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(x1), uintptr(y1), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(x2), uintptr(y2))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawCircleDot 绘制实心状态圆点。
func DrawCircleDot(hdc uintptr, theme *GDITheme, cx, cy, r int32, col uint32) {
	br := theme.Brush(col)
	nullPen, _, _ := procGetStockObject.Call(NULL_PEN)
	oldBr, _, _ := procSelectObject.Call(hdc, br)
	oldPen, _, _ := procSelectObject.Call(hdc, nullPen)
	_, _, _ = procEllipse.Call(hdc, uintptr(cx-r), uintptr(cy-r), uintptr(cx+r+1), uintptr(cy+r+1))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
	_, _, _ = procSelectObject.Call(hdc, oldBr)
}

// DrawTextInRect 在指定矩形内透明绘制 UTF-16 文本。
func DrawTextInRect(hdc uintptr, text string, rc RECT, font uintptr, col uint32, flags uint32) int32 {
	if text == "" || rc.Right <= rc.Left {
		return 0
	}
	u16, err := windows.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return 0
	}
	oldFont, _, _ := procSelectObject.Call(hdc, font)
	oldMode, _, _ := procSetBkMode.Call(hdc, TRANSPARENT)
	oldCol, _, _ := procSetTextColor.Call(hdc, uintptr(col))

	r := rc
	h, _, _ := procDrawTextW.Call(
		hdc,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		uintptr(unsafe.Pointer(&r)),
		uintptr(flags|DT_NOPREFIX),
	)

	_, _, _ = procSetTextColor.Call(hdc, oldCol)
	_, _, _ = procSetBkMode.Call(hdc, oldMode)
	_, _, _ = procSelectObject.Call(hdc, oldFont)
	return int32(h)
}

// MeasureTextWidth 计算单行文本的物理像素宽度。
func MeasureTextWidth(hdc uintptr, text string, font uintptr) int32 {
	if text == "" {
		return 0
	}
	u16, err := windows.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return 0
	}
	oldFont, _, _ := procSelectObject.Call(hdc, font)
	rc := RECT{Left: 0, Top: 0, Right: 4096, Bottom: 200}
	_, _, _ = procDrawTextW.Call(
		hdc,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		uintptr(unsafe.Pointer(&rc)),
		uintptr(DT_CALCRECT|DT_SINGLELINE|DT_NOPREFIX),
	)
	_, _, _ = procSelectObject.Call(hdc, oldFont)
	return rc.Right - rc.Left
}

// MeasureWrappedTextHeight 计算折行文本在给定最大宽度下的物理像素高度。
func MeasureWrappedTextHeight(hdc uintptr, text string, font uintptr, maxW int32) int32 {
	if text == "" || maxW <= 0 {
		return 0
	}
	u16, err := windows.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return 0
	}
	oldFont, _, _ := procSelectObject.Call(hdc, font)
	rc := RECT{Left: 0, Top: 0, Right: maxW, Bottom: 0}
	_, _, _ = procDrawTextW.Call(
		hdc,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		uintptr(unsafe.Pointer(&rc)),
		uintptr(DT_CALCRECT|DT_WORDBREAK|DT_EDITCONTROL|DT_NOPREFIX),
	)
	_, _, _ = procSelectObject.Call(hdc, oldFont)
	return rc.Bottom - rc.Top
}

// --- 几何矢量图标绘制（严格对应 docs/UI_DESIGN.md 第 5 节，零外部位图依赖）---

func ptIcon(ox, oy int32, lx, ly int, dpi uint32) POINT {
	return POINT{
		X: ox + int32(Scale(lx, dpi)),
		Y: oy + int32(Scale(ly, dpi)),
	}
}

func iconStrokeWidth(dpi uint32) int {
	w := Scale(1, dpi)
	if w < 1 {
		w = 1
	}
	return w
}

// DrawIconCheckbox 绘制 14×14 逻辑网格复选框与白色对勾。
func DrawIconCheckbox(hdc uintptr, theme *GDITheme, ox, oy int32, checked bool, fillCol uint32, dpi uint32) {
	p1 := ptIcon(ox, oy, 1, 1, dpi)
	p2 := ptIcon(ox, oy, 13, 13, dpi)
	rc := RECT{Left: p1.X, Top: p1.Y, Right: p2.X, Bottom: p2.Y}
	rad := int32(Scale(3, dpi))
	if !checked {
		DrawRoundRect(hdc, theme, rc, rad, ColBgCard, true, ColBorderCardHover, BorderWidth(dpi))
		return
	}
	DrawRoundRect(hdc, theme, rc, rad, fillCol, false, 0, 0)
	sw := Scale(2, dpi)
	if dpi < 144 {
		sw = 2
	}
	pen := theme.GeometricPen(ColTextInverse, sw)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	pts := []POINT{
		ptIcon(ox, oy, 3, 7, dpi),
		ptIcon(ox, oy, 6, 10, dpi),
		ptIcon(ox, oy, 11, 4, dpi),
	}
	_, _, _ = procPolyline.Call(hdc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconChevron 绘制 12×12 展开/折叠三角折线。
func DrawIconChevron(hdc uintptr, theme *GDITheme, ox, oy int32, expanded bool, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	var pts []POINT
	if expanded {
		pts = []POINT{
			ptIcon(ox, oy, 3, 4, dpi),
			ptIcon(ox, oy, 6, 8, dpi),
			ptIcon(ox, oy, 9, 4, dpi),
		}
	} else {
		pts = []POINT{
			ptIcon(ox, oy, 4, 3, dpi),
			ptIcon(ox, oy, 8, 6, dpi),
			ptIcon(ox, oy, 4, 9, dpi),
		}
	}
	_, _, _ = procPolyline.Call(hdc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconEdgeHide 绘制 12×12 贴边图标（支持左右镜像）。
func DrawIconEdgeHide(hdc uintptr, theme *GDITheme, ox, oy int32, leftSide bool, col uint32, dpi uint32) {
	mx := func(x int) int {
		if leftSide {
			return 12 - x
		}
		return x
	}
	sw := iconStrokeWidth(dpi)
	penBold := theme.GeometricPen(col, maxInt(2, Scale(2, dpi)))
	oldPen, _, _ := procSelectObject.Call(hdc, penBold)
	pTop := ptIcon(ox, oy, mx(10), 2, dpi)
	pBot := ptIcon(ox, oy, mx(10), 10, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(pTop.X), uintptr(pTop.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(pBot.X), uintptr(pBot.Y))

	pen := theme.GeometricPen(col, sw)
	_, _, _ = procSelectObject.Call(hdc, pen)
	pL := ptIcon(ox, oy, mx(2), 6, dpi)
	pR := ptIcon(ox, oy, mx(7), 6, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(pL.X), uintptr(pL.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(pR.X), uintptr(pR.Y))

	arrow := []POINT{
		ptIcon(ox, oy, mx(5), 4, dpi),
		ptIcon(ox, oy, mx(7), 6, dpi),
		ptIcon(ox, oy, mx(5), 8, dpi),
	}
	_, _, _ = procPolyline.Call(hdc, uintptr(unsafe.Pointer(&arrow[0])), uintptr(len(arrow)))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconPinTop 绘制 12×12 图钉图标。
func DrawIconPinTop(hdc uintptr, theme *GDITheme, ox, oy int32, filled bool, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	var br uintptr
	if filled {
		br = theme.Brush(col)
	} else {
		br, _, _ = procGetStockObject.Call(NULL_BRUSH)
	}
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	oldBr, _, _ := procSelectObject.Call(hdc, br)

	// 钉帽横线 (3,2)->(9,2)
	c1, c2 := ptIcon(ox, oy, 3, 2, dpi), ptIcon(ox, oy, 9, 2, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(c1.X), uintptr(c1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(c2.X), uintptr(c2.Y))

	// 钉身梯形
	body := []POINT{
		ptIcon(ox, oy, 4, 2, dpi),
		ptIcon(ox, oy, 8, 2, dpi),
		ptIcon(ox, oy, 7, 6, dpi),
		ptIcon(ox, oy, 5, 6, dpi),
	}
	_, _, _ = procPolygon.Call(hdc, uintptr(unsafe.Pointer(&body[0])), uintptr(len(body)))

	// 底座翼线与针尖
	w1, w2 := ptIcon(ox, oy, 2, 6, dpi), ptIcon(ox, oy, 10, 6, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(w1.X), uintptr(w1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(w2.X), uintptr(w2.Y))
	n1, n2 := ptIcon(ox, oy, 6, 6, dpi), ptIcon(ox, oy, 6, 11, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(n1.X), uintptr(n1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(n2.X), uintptr(n2.Y))

	_, _, _ = procSelectObject.Call(hdc, oldBr)
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconDesktopPin 绘制 12×12 桌面显示器贴纸图标。
func DrawIconDesktopPin(hdc uintptr, theme *GDITheme, ox, oy int32, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	nullBr, _, _ := procGetStockObject.Call(NULL_BRUSH)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	oldBr, _, _ := procSelectObject.Call(hdc, nullBr)

	p1, p2 := ptIcon(ox, oy, 1, 2, dpi), ptIcon(ox, oy, 11, 9, dpi)
	rad := int32(Scale(2, dpi))
	_, _, _ = procRoundRect.Call(hdc, uintptr(p1.X), uintptr(p1.Y), uintptr(p2.X), uintptr(p2.Y), uintptr(rad), uintptr(rad))

	// 左下角小贴纸实心块
	s1, s2 := ptIcon(ox, oy, 3, 5, dpi), ptIcon(ox, oy, 6, 7, dpi)
	FillRectColor(hdc, theme, RECT{Left: s1.X, Top: s1.Y, Right: s2.X, Bottom: s2.Y}, col)

	// 底座
	b1, b2 := ptIcon(ox, oy, 6, 9, dpi), ptIcon(ox, oy, 6, 11, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(b1.X), uintptr(b1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(b2.X), uintptr(b2.Y))
	f1, f2 := ptIcon(ox, oy, 4, 11, dpi), ptIcon(ox, oy, 8, 11, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(f1.X), uintptr(f1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(f2.X), uintptr(f2.Y))

	_, _, _ = procSelectObject.Call(hdc, oldBr)
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconReload 绘制 12×12 刷新双弧箭头图标。
func DrawIconReload(hdc uintptr, theme *GDITheme, ox, oy int32, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)

	tl, br := ptIcon(ox, oy, 2, 2, dpi), ptIcon(ox, oy, 10, 10, dpi)
	st, ed := ptIcon(ox, oy, 9, 4, dpi), ptIcon(ox, oy, 8, 9, dpi)
	_, _, _ = procArc.Call(hdc, uintptr(tl.X), uintptr(tl.Y), uintptr(br.X), uintptr(br.Y), uintptr(st.X), uintptr(st.Y), uintptr(ed.X), uintptr(ed.Y))

	arrow := []POINT{
		ptIcon(ox, oy, 7, 2, dpi),
		ptIcon(ox, oy, 10, 2, dpi),
		ptIcon(ox, oy, 10, 5, dpi),
	}
	_, _, _ = procPolyline.Call(hdc, uintptr(unsafe.Pointer(&arrow[0])), uintptr(len(arrow)))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconLock 绘制 12×12 锁定/未锁定图标。
func DrawIconLock(hdc uintptr, theme *GDITheme, ox, oy int32, locked bool, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)

	// 锁梁半圆弧
	a1, a2 := ptIcon(ox, oy, 4, 1, dpi), ptIcon(ox, oy, 8, 7, dpi)
	s1, s2 := ptIcon(ox, oy, 8, 4, dpi), ptIcon(ox, oy, 4, 4, dpi)
	_, _, _ = procArc.Call(hdc, uintptr(a1.X), uintptr(a1.Y), uintptr(a2.X), uintptr(a2.Y), uintptr(s1.X), uintptr(s1.Y), uintptr(s2.X), uintptr(s2.Y))

	l1, l2 := ptIcon(ox, oy, 4, 4, dpi), ptIcon(ox, oy, 4, 5, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(l1.X), uintptr(l1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(l2.X), uintptr(l2.Y))
	if locked {
		r1, r2 := ptIcon(ox, oy, 8, 4, dpi), ptIcon(ox, oy, 8, 5, dpi)
		_, _, _ = procMoveToEx.Call(hdc, uintptr(r1.X), uintptr(r1.Y), 0)
		_, _, _ = procLineTo.Call(hdc, uintptr(r2.X), uintptr(r2.Y))
	}

	b1, b2 := ptIcon(ox, oy, 2, 5, dpi), ptIcon(ox, oy, 10, 11, dpi)
	rc := RECT{Left: b1.X, Top: b1.Y, Right: b2.X, Bottom: b2.Y}
	if locked {
		DrawRoundRect(hdc, theme, rc, int32(Scale(2, dpi)), col, false, 0, 0)
		dot := ptIcon(ox, oy, 6, 8, dpi)
		DrawCircleDot(hdc, theme, dot.X, dot.Y, int32(maxInt(1, Scale(1, dpi))), ColTextInverse)
	} else {
		DrawRoundRect(hdc, theme, rc, int32(Scale(2, dpi)), ColBgCard, true, col, iconStrokeWidth(dpi))
	}

	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconFolder 绘制 12×12 文件夹图标。
func DrawIconFolder(hdc uintptr, theme *GDITheme, ox, oy int32, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	nullBr, _, _ := procGetStockObject.Call(NULL_BRUSH)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	oldBr, _, _ := procSelectObject.Call(hdc, nullBr)

	pts := []POINT{
		ptIcon(ox, oy, 1, 3, dpi),
		ptIcon(ox, oy, 5, 3, dpi),
		ptIcon(ox, oy, 6, 4, dpi),
		ptIcon(ox, oy, 11, 4, dpi),
		ptIcon(ox, oy, 11, 10, dpi),
		ptIcon(ox, oy, 1, 10, dpi),
	}
	_, _, _ = procPolygon.Call(hdc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	_, _, _ = procSelectObject.Call(hdc, oldBr)
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconCopy 绘制 12×12 复制双页图标。
func DrawIconCopy(hdc uintptr, theme *GDITheme, ox, oy int32, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	nullBr, _, _ := procGetStockObject.Call(NULL_BRUSH)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	oldBr, _, _ := procSelectObject.Call(hdc, nullBr)

	back := []POINT{
		ptIcon(ox, oy, 2, 8, dpi),
		ptIcon(ox, oy, 2, 2, dpi),
		ptIcon(ox, oy, 8, 2, dpi),
	}
	_, _, _ = procPolyline.Call(hdc, uintptr(unsafe.Pointer(&back[0])), uintptr(len(back)))

	p1, p2 := ptIcon(ox, oy, 4, 4, dpi), ptIcon(ox, oy, 10, 11, dpi)
	rad := int32(Scale(2, dpi))
	_, _, _ = procRoundRect.Call(hdc, uintptr(p1.X), uintptr(p1.Y), uintptr(p2.X), uintptr(p2.Y), uintptr(rad), uintptr(rad))

	_, _, _ = procSelectObject.Call(hdc, oldBr)
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconMinimize 绘制 12×12 收起到托盘底部横线图标。
func DrawIconMinimize(hdc uintptr, theme *GDITheme, ox, oy int32, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, maxInt(1, Scale(2, dpi)))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	p1, p2 := ptIcon(ox, oy, 2, 9, dpi), ptIcon(ox, oy, 10, 9, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(p1.X), uintptr(p1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(p2.X), uintptr(p2.Y))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconPlus 绘制 12×12 加号图标。
func DrawIconPlus(hdc uintptr, theme *GDITheme, ox, oy int32, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	h1, h2 := ptIcon(ox, oy, 2, 6, dpi), ptIcon(ox, oy, 10, 6, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(h1.X), uintptr(h1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(h2.X), uintptr(h2.Y))
	v1, v2 := ptIcon(ox, oy, 6, 2, dpi), ptIcon(ox, oy, 6, 10, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(v1.X), uintptr(v1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(v2.X), uintptr(v2.Y))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

// DrawIconClose 绘制 12×12 关闭交叉斜线图标。
func DrawIconClose(hdc uintptr, theme *GDITheme, ox, oy int32, col uint32, dpi uint32) {
	pen := theme.GeometricPen(col, iconStrokeWidth(dpi))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	a1, a2 := ptIcon(ox, oy, 3, 3, dpi), ptIcon(ox, oy, 9, 9, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(a1.X), uintptr(a1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(a2.X), uintptr(a2.Y))
	b1, b2 := ptIcon(ox, oy, 9, 3, dpi), ptIcon(ox, oy, 3, 9, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(b1.X), uintptr(b1.Y), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(b2.X), uintptr(b2.Y))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// --- 剪贴板与目录打开基础函数 ---

// CopyTextToClipboard 将文本以 CF_UNICODETEXT 写入 Windows 系统剪贴板。
func CopyTextToClipboard(hwnd uintptr, text string) bool {
	u16, err := windows.UTF16FromString(text)
	if err != nil {
		return false
	}
	byteLen := uintptr(len(u16) * 2)

	ok, _, _ := procOpenClipboard.Call(hwnd)
	if ok == 0 {
		return false
	}
	defer procCloseClipboard.Call()

	_, _, _ = procEmptyClipboard.Call()
	hMem, _, _ := procGlobalAlloc.Call(GMEM_MOVEABLE, byteLen)
	if hMem == 0 {
		return false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return false
	}

	dst := unsafe.Slice((*uint16)(uintptrToPtr(ptr)), len(u16))
	copy(dst, u16)
	_, _, _ = procGlobalUnlock.Call(hMem)

	res, _, _ := procSetClipboardData.Call(CF_UNICODETEXT, hMem)
	if res == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return false
	}
	return true
}

// OpenPathInExplorer 使用 ShellExecuteW 在资源管理器中打开本地或共享路径。
// 若本地路径明确不存在，返回 opened=false 以便上层降级复制路径并提示用户。
func OpenPathInExplorer(path string) (opened bool, notExist bool) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return false, true
	}
	// 非 UNC 路径先检查本地是否存在，避免资源管理器静默无响应。
	if !strings.HasPrefix(trimmed, `\\`) {
		if _, err := os.Stat(trimmed); err != nil {
			if os.IsNotExist(err) {
				return false, true
			}
		}
	}
	verb := utf16Ptr("open")
	target := utf16Ptr(trimmed)
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(target)),
		0,
		0,
		SW_SHOW,
	)
	return ret > 32, false
}
