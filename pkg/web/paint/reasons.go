package paint

// Reasons are why something has a layer of its own, a bit each, in the order of Blink's
// compositing_reasons.cc.
type Reasons uint64

const (
	Why3DTransform Reasons = 1 << iota
	Why3DScale
	Why3DRotate
	Why3DTranslate
	WhyTrivial3DTransform
	WhyIFrame
	WhyActiveTransformAnimation
	WhyActiveScaleAnimation
	WhyActiveRotateAnimation
	WhyActiveTranslateAnimation
	WhyActiveOpacityAnimation
	WhyActiveFilterAnimation
	WhyActiveBackdropFilterAnimation
	WhyAffectedByOuterViewportBoundsDelta
	WhyAffectedBySafeAreaBottom
	WhyFixedPosition
	WhyUndoOverscroll
	WhyStickyPosition
	WhyAnchorPosition
	WhyBackdropFilter
	WhyBackdropFilterMask
	WhyFixedBackdropInOverscrollAreaParent
	WhyOverscrollContainer
	WhyRootScroller
	WhyViewport
	WhyWillChangeTransform
	WhyWillChangeScale
	WhyWillChangeRotate
	WhyWillChangeTranslate
	WhyWillChangeOpacity
	WhyWillChangeFilter
	WhyWillChangeBackdropFilter
	WhyWillChangeClipPath
	WhyWillChangeMixBlendMode
	WhyWillChangeMask
	WhyWillChangeOther
	WhyBackfaceInvisibility3DAncestor
	WhyTransform3DSceneLeaf
	WhyPerspectiveWith3DDescendants
	WhyPreserve3DWith3DDescendants
	WhyViewTransitionElement
	WhyViewTransitionPseudoElement
	WhyViewTransitionElementDescendantWithClipPath
	WhyOverflowScrolling
	WhyElementCapture
	WhyOverlap
	WhyBackfaceVisibilityHidden
	WhyFixedAttachmentBackground
	WhyCaret
	WhyVideo
	WhyCanvas
	WhyCanvasDrawableElement
	WhyPlugin
	WhyScrollbar
	WhyLinkHighlight
	WhyDevToolsOverlay
	WhyViewTransitionContent
	WhyUnboundedElement
)

// reasonNames are the id and the description of each.
var reasonNames = [...][2]string{
	{"3DTransform", "Has a 3d transform."},
	{"3DScale", "Has a 3d scale."},
	{"3DRotate", "Has a 3d rotate."},
	{"3DTranslate", "Has a 3d translate."},
	{"Trivial3DTransform", "Has a trivial 3d transform."},
	{"IFrame", "Is an accelerated iFrame."},
	{"ActiveTransformAnimation", "Has an active accelerated transform animation or transition."},
	{"ActiveScaleAnimation", "Has an active accelerated scale animation or transition."},
	{"ActiveRotateAnimation", "Has an active accelerated rotate animation or transition."},
	{"ActiveTranslateAnimation", "Has an active accelerated translate animation or transition."},
	{"ActiveOpacityAnimation", "Has an active accelerated opacity animation or transition."},
	{"ActiveFilterAnimation", "Has an active accelerated filter animation or transition."},
	{"ActiveBackdropFilterAnimation", "Has an active accelerated backdrop filter animation or transition."},
	{"AffectedByOuterViewportBoundsDelta", "Is fixed position affected by outer viewport bounds delta."},
	{"AffectedBySafeAreaBottom", "Is fixed position affected by safe area bottom."},
	{"FixedPosition", "Is fixed position in a scrollable view."},
	{"UndoOverscroll", "Is fixed position that should undo overscroll of the viewport."},
	{"StickyPosition", "Is sticky position."},
	{"AnchorPosition", "Is an anchor-positioned element translated by its anchor's scroll offset."},
	{"BackdropFilter", "Has a backdrop filter."},
	{"BackdropFilterMask", "Is a mask for backdrop filter."},
	{"FixedBackdropInOverscrollAreaParent", "Is a fixed backdrop inside an overscroll area parent scroller."},
	{"OverscrollContainer", "Is an overscroll container that chains scrolls to its overscroll areas."},
	{"RootScroller", "Is the document.rootScroller."},
	{"Viewport", "Is for the visual viewport."},
	{"WillChangeTransform", "Has a will-change: transform compositing hint."},
	{"WillChangeScale", "Has a will-change: scale compositing hint."},
	{"WillChangeRotate", "Has a will-change: rotate compositing hint."},
	{"WillChangeTranslate", "Has a will-change: translate compositing hint."},
	{"WillChangeOpacity", "Has a will-change: opacity compositing hint."},
	{"WillChangeFilter", "Has a will-change: filter compositing hint."},
	{"WillChangeBackdropFilter", "Has a will-change: backdrop-filter compositing hint."},
	{"WillChangeClipPath", "Has a will-change: clip-path compositing hint."},
	{"WillChangeMixBlendMode", "Has a will-change: mix-blend-mode compositing hint."},
	{"WillChangeMask", "Has a will-change: mask compositing hint."},
	{"WillChangeOther", "Has a will-change compositing hint other than transform, opacity, filter and backdrop-filter."},
	{"BackfaceInvisibility3DAncestor", "Ancestor in same 3D rendering context has a hidden backface."},
	{"Transform3DSceneLeaf", "Leaf of a 3D scene, for flattening its descendants into that scene."},
	{"PerspectiveWith3DDescendants", "Has a perspective transform that needs to be known by compositor because of 3d descendants."},
	{"Preserve3DWith3DDescendants", "Has a preserves-3d property that needs to be known by compositor because of 3d descendants."},
	{"ViewTransitionElement", "This element is shared during view transition."},
	{"ViewTransitionPseudoElement", "This element is a part of a pseudo-element tree representing the view transition."},
	{"ViewTransitionElementDescendantWithClipPath", "This element's ancestor is shared during view transition and it has a clip-path"},
	{"OverflowScrolling", "Is a scrollable overflow element using accelerated scrolling."},
	{"ElementCapture", "This element is undergoing element-level capture."},
	{"Overlap", "Overlaps other composited content."},
	{"BackfaceVisibilityHidden", "Has backface-visibility: hidden."},
	{"FixedAttachmentBackground", "Is an accelerated background-attachment:fixed background."},
	{"Caret", "Is a caret in an editor."},
	{"Video", "Is an accelerated video."},
	{"Canvas", "Is an accelerated canvas, or is a display list backed canvas that was promoted to a layer based on a performance heuristic."},
	{"CanvasDrawableElement", "Is a drawable descendant of a canvas with 'content=drawable' attribute."},
	{"Plugin", "Is an accelerated plugin."},
	{"Scrollbar", "Is an accelerated scrollbar."},
	{"LinkHighlight", "Is a tap highlight on a link."},
	{"DevToolsOverlay", "Is DevTools overlay."},
	{"ViewTransitionContent", "The layer containing the contents of a view transition element."},
	{"UnboundedElement", "Is an active unbounded element."},
}

// Names are the ids and the descriptions of those in r.
func (r Reasons) Names() (ids, text []string) {
	ids, text = []string{}, []string{}
	for i, n := range reasonNames {
		if r&(1<<i) != 0 {
			ids, text = append(ids, n[0]), append(text, n[1])
		}
	}
	return ids, text
}
