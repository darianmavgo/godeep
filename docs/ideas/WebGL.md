# A real WebGL for Gomium

Status 2026-12-27: an idea, waiting for a decision. It would change every page that uses WebGL, and what sites can read from it.

## Today

`WebGLRenderingContext` in `pkg/web/js/prelude/30_bom.js` doesn't run shaders. It guesses one color from the text of the fragment shader and takes the attribute with "pos" or "vert" in its name as the position, without any matrix. Textures, blending functions, line widths, framebuffers and varyings do nothing. So most WebGL pages stay empty or draw wrong triangles.

In the developer tools one thing needs it: the 3D view of the Layers panel (`panels/layer_viewer/Layers3DView.ts`). The list of layers, their details and the paint profiler work without it. The view says that it isn't available.

## What the 3D view needs at least

- One program. Vertex shader: a `mat4` uniform times `vec4(attribute vec3, 1.0)`, and two varyings (`vec4`, `vec2`). Fragment shader: `texture2D(sampler, uv) * color`.
- `drawArrays` with `TRIANGLE_FAN`, `LINE_LOOP` and `LINE_STRIP`, and `lineWidth`.
- Textures from a picture and from a `Uint8Array`, with `UNPACK_FLIP_Y_WEBGL`, `LINEAR` filters and `CLAMP_TO_EDGE`.
- `blendFunc(SRC_ALPHA, ONE_MINUS_SRC_ALPHA)`, `DEPTH_TEST`, `clear`, `viewport`.
- Speed: about ten rectangles as large as the canvas for each frame while it is turned.

## Plan

A package `pkg/web/gl` in Go, written for WebGL 1 in general and not for that shader:

1. A GLSL ES 1.00 compiler: preprocessor, types, structs, arrays, swizzles, functions, control flow, `discard` and the built-in functions. Its errors go to `getShaderInfoLog` and `COMPILE_STATUS`. It makes a tree of steps that work on 64 fragments at a time with a mask, so that branches and loops stay cheap.
2. A linker: attributes, uniforms and varyings with their types and places, also for `getActiveAttrib` and `getActiveUniform`.
3. A rasterizer: clipping at the near plane, perspective-correct varyings, depth, blending, scissor, wide lines and points.
4. Textures and framebuffers, with mipmaps and the filters.
5. The WebGL class keeps its checks in JavaScript and sends draws with one new host call. Buffers have to go to Go as bytes, not as base64.

GLSL ES 3.00 and the rest of WebGL 2 come after that. Compare with Chromium 162 on SwiftShader, on local pages. What `getParameter`, the extensions and the renderer names answer is a separate choice and shouldn't change along with it.
