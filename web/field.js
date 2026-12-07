// Each strand is a line strip sampled on the GPU. The two agents have
// distinct colours; only the bridge carries a pulse from sender to recipient.
const vertexSource = `
precision highp float;
attribute vec2 parameter;
uniform vec2 viewport;
uniform vec2 pointer;
uniform float clock;
uniform mediump float part;
uniform float compact;
uniform float stage;
uniform float pixelRatio;
varying mediump vec3 tint;
varying mediump float light;
varying mediump vec2 position;
const float tau = 6.2831853;

mat2 rotate(float angle) {
  return mat2(cos(angle), sin(angle), -sin(angle), cos(angle));
}
void main() {
  position = parameter;
  if (part < -.5) {
    gl_Position = vec4(parameter * 2. - 1., 0., 1.);
    tint = vec3(0.);
    light = 0.;
    return;
  }
  float u = parameter.x;
  float v = parameter.y;
  float phase = tau * v;
  float angle = tau * u;
  float t = clock;
  vec3 cold = vec3(.48, .35, 1.);
  vec3 warm = vec3(1., .39, .16);
  if (compact > .5 && (stage < .5 || stage > 2.5)) {
    cold = vec3(.23, .86, .76);
    warm = vec3(.64, .47, 1.);
  }
  float travel = fract(.30 + t * .24);
  if (compact < .5) travel = 1. - abs(1. - mod(.30 + t * .24, 2.));
  bool backwards = compact > .5 && stage > 1.5;
  if (backwards) travel = 1. - travel;
  vec3 p;
  if (part < 1.5) {
    float side = part * 2. - 1.;
    // A rippled torus with a twisting cross-section. The distant strands
    // are dimmed to make the opening and the near edge readable.
    float twist = phase + 2. * angle + .45 * sin(angle * 3. + side * t * .14);
    float major = .68 + .12 * sin(angle * 3. + phase * .6 + side * t * .15);
    float radius = major + .235 * cos(twist);
    p = vec3(radius * cos(angle), radius * sin(angle), .35 * sin(twist));
    p.xz = rotate(side * .84 + .10 * sin(t * .19 + side)) * p.xz;
    p.yz = rotate(.28 + side * .25) * p.yz;
    p.xy = rotate(side * -.47) * p.xy;
    if (compact > .5) p *= .40;
    p.x += side * mix(.91, 1.58, compact);
    p.y += side * mix(.19, .0, compact);
    tint = mix(cold, warm, part);
    float ridge = .5 + .5 * sin(phase * 3. + angle * 2.);
    float face = smoothstep(-.5, .64, p.z);
    light = .12 + .24 * ridge + .50 * face;
    tint = mix(tint, vec3(1., .90, .86), .35 * pow(ridge, 5.) * face);
  } else if (part < 2.5 || part > 3.5) {
    if (part > 3.5) {
      u = travel;
      angle = tau * u;
      phase = 0.;
    }
    float envelope = sin(3.14159 * u);
    float wave = angle * mix(1.4, 2.35, compact) + phase + t * .28;
    float span = mix(.95, 1.6, compact);
    p.x = mix(-span, span, u);
    float spread = mix(.09, .30, compact) * envelope;
    p.y = mix(.19 * (2. * u - 1.), .0, compact) + spread * sin(wave);
    p.z = spread * cos(wave) + .2;
    p.y += envelope * sin(angle + t * .19) * mix(.13, .045, compact);
    float distanceFromPulse = (u - travel) / .083;
    float pulse = exp(-distanceFromPulse * distanceFromPulse);
    tint = mix(mix(cold, warm, u), vec3(1., .94, .90), pulse * .9);
    light = .15 + .19 * (.5 + .5 * cos(phase)) + .65 * pulse;
    if (part > 3.5) {
      tint = mix(cold, warm, u) + vec3(.25);
      light = 1.;
    }
  } else {
    // Dust sits at several depths and moves less than the foreground.
    p = vec3((u - .5) * 4.3, (v - .5) * mix(2.75, 1.3, compact),
             fract(sin(phase * 389.) * 934.232) - .5);
    p.y += .025 * sin(t * .23 + angle * 8.);
    tint = mix(cold, warm, u);
    light = .25 + .42 * pow(.5 + .5 * sin(phase * 16. + .65 * t), 3.);
  }
  p.xz = rotate(.10 * pointer.x) * p.xz;
  p.yz = rotate(.08 * pointer.y) * p.yz;
  float perspective = 4.8 / (4.8 - p.z);
  float aspect = viewport.x / viewport.y;
  float halfWidth = max(2.13, aspect * mix(1.36, .60, compact));
  gl_Position = vec4(p.xy * perspective / vec2(halfWidth, halfWidth / aspect), 0., 1.);
  gl_PointSize = pixelRatio * (part > 3.5 ? 24. : 1. + 1.4 * v);
}`;

const fragmentSource = `
precision mediump float;
uniform mediump float part;
varying mediump vec3 tint;
varying mediump float light;
varying mediump vec2 position;
void main() {
  if (part < -.5) {
    vec2 a = (position - vec2(.30,.46)) * vec2(1.45, 1.);
    vec2 b = (position - vec2(.71,.54)) * vec2(1.45, 1.);
    float edge = smoothstep(0., .12, min(min(position.x, 1.-position.x), min(position.y,1.-position.y)));
    vec3 haze = vec3(.073,.043,.15) * exp(-dot(a,a)*15.) +
                vec3(.12,.047,.028) * exp(-dot(b,b)*15.);
    gl_FragColor = vec4(edge * haze, 1.);
    return;
  }
  float strength = light;
  if (part > 3.5) {
    float radius = length(gl_PointCoord - .5);
    strength *= exp(-10. * radius) + .6 * (1. - smoothstep(.01, .075, radius));
  } else if (part > 2.5) strength *= 1. - smoothstep(.06, .50, length(gl_PointCoord - .5));
  gl_FragColor = vec4(tint * strength, 1.);
}`;

function compile(gl, type, source) {
  const shader = gl.createShader(type);
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    gl.deleteShader(shader);
    throw new Error('WebGL shader compilation failed');
  }
  return shader;
}

// Each agent uses one indexed line mesh, including all of its strands.
function strands(gl, count, segments) {
  const points = new Float32Array(count * (segments + 1) * 2);
  const edges = new Uint16Array(count * segments * 2);
  let point = 0;
  let edge = 0;
  for (let row = 0; row < count; row++) {
    for (let column = 0; column <= segments; column++) {
      points[point++] = column / segments;
      points[point++] = row / count;
      if (column < segments) {
        const i = row * (segments + 1) + column;
        edges[edge++] = i;
        edges[edge++] = i + 1;
      }
    }
  }
  return geometry(gl, points, edges);
}

function geometry(gl, points, edges) {
  const vertices = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vertices);
  gl.bufferData(gl.ARRAY_BUFFER, points, gl.STATIC_DRAW);
  let indices = null;
  if (edges) {
    indices = gl.createBuffer();
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, indices);
    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, edges, gl.STATIC_DRAW);
  }
  return { vertices, indices, count: edges ? edges.length : points.length / 2 };
}

function dust(gl, count) {
  const points = new Float32Array(count * 2);
  let seed = 1947;
  for (let i = 0; i < points.length; i++) {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    points[i] = seed / 4294967296;
  }
  return geometry(gl, points);
}

function renderer(gl, compact) {
  const program = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, vertexSource], [gl.FRAGMENT_SHADER, fragmentSource]]) {
    const shader = compile(gl, type, source);
    gl.attachShader(program, shader);
    gl.deleteShader(shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error('WebGL program link failed');
  gl.useProgram(program);
  const locations = Object.fromEntries(['viewport', 'pointer', 'clock', 'part', 'compact', 'stage', 'pixelRatio']
    .map(name => [name, gl.getUniformLocation(program, name)]));
  const attribute = gl.getAttribLocation(program, 'parameter');
  const agent = strands(gl, compact ? 32 : 86, compact ? 80 : 144);
  const bridge = strands(gl, compact ? 36 : 25, 100);
  const stars = dust(gl, compact ? 100 : 310);
  const packet = geometry(gl, new Float32Array([0, 0]));
  const backdrop = geometry(gl, new Float32Array([0, 0, 2, 0, 0, 2]));
  const layers = [[-1, backdrop], [0, agent], [1, agent], [2, bridge], [3, stars], [4, packet]];
  gl.clearColor(11 / 255, 11 / 255, 18 / 255, 1);
  gl.enable(gl.BLEND);
  gl.blendFunc(gl.ONE, gl.ONE);
  gl.enableVertexAttribArray(attribute);
  gl.uniform1f(locations.compact, Number(compact));

  return (width, height, ratio, time, pointer, stage) => {
    gl.viewport(0, 0, width, height);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.uniform2f(locations.viewport, width, height);
    gl.uniform2fv(locations.pointer, pointer);
    gl.uniform1f(locations.clock, time);
    gl.uniform1f(locations.stage, stage);
    gl.uniform1f(locations.pixelRatio, ratio);
    for (const [part, mesh] of layers) {
      gl.uniform1f(locations.part, part);
      gl.bindBuffer(gl.ARRAY_BUFFER, mesh.vertices);
      gl.vertexAttribPointer(attribute, 2, gl.FLOAT, false, 0, 0);
      if (mesh.indices) {
        gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, mesh.indices);
        gl.drawElements(gl.LINES, mesh.count, gl.UNSIGNED_SHORT, 0);
      } else {
        gl.drawArrays(part < 0 ? gl.TRIANGLES : gl.POINTS, 0, mesh.count);
      }
    }
  };
}

export function mountField(canvas, compact, playing) {
  let draw;
  let frame = 0;
  let visible = false;
  let previous = 0;
  let time = 1.3;
  let stage = 0;
  let dirty = true;
  const pointer = [0, 0];
  const target = [0, 0];

  function schedule() {
    if (draw && visible && !document.hidden && !frame && (playing() || dirty)) {
      frame = requestAnimationFrame(render);
    }
  }
  function render(now) {
    frame = 0;
    if (!visible || document.hidden || !draw) return;
    // Limit GPU work on high-refresh displays and after switching tabs.
    if (!dirty && now - previous < 1000 / 35) return schedule();
    if (previous && playing()) time += Math.min((now - previous) / 1000, .08);
    previous = now;
    const ratio = Math.min(devicePixelRatio || 1, 1.5);
    const width = Math.max(1, Math.round(canvas.clientWidth * ratio));
    const height = Math.max(1, Math.round(canvas.clientHeight * ratio));
    if (canvas.width !== width || canvas.height !== height) {
      canvas.width = width;
      canvas.height = height;
    }
    for (let i = 0; i < 2; i++) pointer[i] += (target[i] - pointer[i]) * .10;
    draw(width, height, ratio, time, pointer, stage);
    canvas.classList.add('ready');
    dirty = false;
    schedule();
  }
  function reset() {
    if (frame) cancelAnimationFrame(frame);
    frame = 0;
    previous = 0;
    dirty = true;
    schedule();
  }
  function initialize() {
    try {
      const gl = canvas.getContext('webgl', {alpha: false, depth: false, stencil: false, antialias: true, powerPreference: 'low-power'});
      if (gl) draw = renderer(gl, compact);
    } catch {
      draw = null;
    }
    reset();
  }
  canvas.addEventListener('webglcontextlost', event => {
    event.preventDefault();
    draw = null;
    canvas.classList.remove('ready');
    reset();
  });
  canvas.addEventListener('webglcontextrestored', initialize);
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    if (visible && !draw && !canvas.dataset.initialized) {
      canvas.dataset.initialized = 'true';
      initialize();
    } else reset();
  }).observe(canvas);
  new ResizeObserver(reset).observe(canvas);
  document.addEventListener('visibilitychange', reset);
  canvas.addEventListener('pointermove', event => {
    if (!playing() || event.pointerType === 'touch') return;
    const box = canvas.getBoundingClientRect();
    target[0] = (event.clientX - box.left) / box.width * 2 - 1;
    target[1] = 1 - (event.clientY - box.top) / box.height * 2;
  });
  canvas.addEventListener('pointerleave', () => target.fill(0));
  return { reset, setStage(value) { stage = value; reset(); } };
}
