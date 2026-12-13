// A closed surface with a slow, travelling displacement. Both the silhouette
// and the studio reflections follow the displaced mesh.
const vertexShader = `
  attribute vec3 position;
  uniform float time;
  uniform vec2 tilt;
  varying vec3 normal;

  mat2 turn(float angle) {
    float s = sin(angle), c = cos(angle);
    return mat2(c, s, -s, c);
  }

  vec3 surface(vec3 p) {
    vec3 q = p;
    q.xz = turn(time * 0.19 + tilt.x) * q.xz;
    q.yz = turn(0.35 * sin(time * 0.31) + tilt.y) * q.yz;
    q.xy = turn(0.41 * q.z + 0.32 * sin(time * 0.23)) * q.xy;
    float wave = sin(4.1*q.y + 0.8*q.x + time*0.52);
    float fold = 4.2*q.x - 2.1*q.z + 1.4*wave - time*0.34;
    float r = 0.78 + 0.094*wave*cos(2.4*q.z - time*0.3)
                   + 0.071*sin(fold)
                   + 0.041*cos(7.1*q.y + 3.1*q.z + 1.33*sin(fold) + time*0.44)
                   + 0.012*sin(5.5*q.z - 12.1*q.y + 2.7*wave + 1.15*sin(fold) - time*0.63);
    return p * r;
  }

  void main() {
    vec3 p = position;
    vec3 a = abs(p.y) < 0.9 ? vec3(0,1,0) : vec3(1,0,0);
    vec3 u = normalize(cross(a,p)) * 0.0015;
    vec3 v = cross(p,u);
    vec3 du = surface(normalize(p+u)) - surface(normalize(p-u));
    vec3 dv = surface(normalize(p+v)) - surface(normalize(p-v));
    normal = normalize(cross(du,dv));
    vec3 point = surface(p);
    gl_Position = vec4(point.xy, -point.z, 1.0);
  }
`;

const fragmentShader = `
  precision highp float;
  varying vec3 normal;

  float band(float d, float w) {
    float v = d/w;
    return exp(-v*v);
  }

  void main() {
    vec3 n = normalize(normal);
    vec3 r = reflect(vec3(0,0,-1), n);
    float rim = pow(1.0 - abs(n.z), 2.0);
    float sky = r.y - 0.26*r.x + 0.18*r.z;
    float edge = r.x + 0.28*r.y + 0.12*r.z;
    vec3 color = vec3(0.004,0.002,0.012);
    // A wide pearl softbox and two much narrower reflected light strips.
    float top = smoothstep(-0.78,0.15,n.y);
    float side = smoothstep(0.14,0.88,abs(n.x));
    float pearl = smoothstep(0.37,1.01,sky) * top;
    color += vec3(0.98,0.74,0.91) * pearl;
    color += vec3(0.18,0.16,0.18) * band(sky-0.93,0.13) * (0.5+0.5*r.x);
    color += vec3(0.83,0.54,0.79) * band(sky-0.39, 0.033) * smoothstep(-0.65,0.91,r.z);
    color += vec3(0.88,0.72,0.93) * band(sky-0.72,0.013) * smoothstep(-0.42,0.75,r.x);
    color += vec3(0.91,0.095,0.71) * smoothstep(0.81,1.06,edge) * (0.35+side*0.75);
    color += vec3(0.84,0.27,0.76) * band(edge-0.94,0.024) * (0.5+0.5*r.y);
    color += vec3(0.51,0.08,0.54) * band(edge-0.72,0.017) * side;
    color += vec3(0.096,0.075,0.97) * smoothstep(0.80,1.04,-edge) * (0.33+side*0.9);
    color += vec3(0.51,0.44,1.0) * band(edge+0.94,0.017) * smoothstep(0.15,0.81,r.z+0.38);
    color += vec3(0.14,0.11,0.56) * band(edge+0.74,0.014) * side;
    color += vec3(0.67,0.47,0.65) * smoothstep(0.73,1.06,-r.y-0.25*r.z) * (0.5+0.5*r.x);
    color += vec3(0.79,0.58,0.77) * band(r.y+0.79+0.25*r.z, 0.017) * smoothstep(-0.2,0.65,-r.z);
    color += vec3(0.81,0.57,0.86) * rim * (0.10+0.74*smoothstep(-0.65,0.2,r.y));
    gl_FragColor = vec4(color,1.0);
  }
`;

function sphere() {
  const rows = 144, columns = 256;
  const vertices = new Float32Array((rows + 1) * columns * 3);
  const indices = new Uint16Array(rows * columns * 6);
  for (let i = 0; i <= rows; i++) {
    const lat = Math.PI * i / rows;
    for (let j = 0; j < columns; j++) {
      const lon = Math.PI * 2 * j / columns;
      const a = i * columns + j;
      const b = i * columns + (j + 1) % columns;
      vertices.set([Math.cos(lon) * Math.sin(lat), Math.cos(lat), Math.sin(lon) * Math.sin(lat)], a * 3);
      if (i < rows) indices.set([a, b, a + columns, b, b + columns, a + columns], a * 6);
    }
  }
  return { vertices, indices };
}

export function createOrb(canvas: HTMLCanvasElement) {
  const gl = canvas.getContext("webgl", { alpha: false, antialias: true, powerPreference: "low-power" });
  if (!gl) return null;

  const program = gl.createProgram();
  if (!program) return null;
  for (const [type, source] of [[gl.VERTEX_SHADER, vertexShader], [gl.FRAGMENT_SHADER, fragmentShader]] as const) {
    const shader = gl.createShader(type);
    if (!shader) {
      gl.deleteProgram(program);
      return null;
    }
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
    gl.deleteShader(shader);
  }
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    gl.deleteProgram(program);
    return null;
  }

  const positions = gl.createBuffer();
  const triangles = gl.createBuffer();
  const dispose = () => {
    gl.deleteBuffer(positions);
    gl.deleteBuffer(triangles);
    gl.deleteProgram(program);
  };
  if (!positions || !triangles) {
    dispose();
    return null;
  }
  gl.useProgram(program);
  const { vertices, indices } = sphere();
  gl.bindBuffer(gl.ARRAY_BUFFER, positions);
  gl.bufferData(gl.ARRAY_BUFFER, vertices, gl.STATIC_DRAW);
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, triangles);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, indices, gl.STATIC_DRAW);
  const position = gl.getAttribLocation(program, "position");
  gl.enableVertexAttribArray(position);
  gl.vertexAttribPointer(position, 3, gl.FLOAT, false, 0, 0);
  const time = gl.getUniformLocation(program, "time");
  const tilt = gl.getUniformLocation(program, "tilt");
  gl.enable(gl.DEPTH_TEST);
  gl.enable(gl.CULL_FACE);

  return {
    draw(seconds: number, x: number, y: number) {
      gl.viewport(0, 0, canvas.width, canvas.height);
      gl.uniform1f(time, seconds);
      gl.uniform2f(tilt, x, y);
      gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
      gl.drawElements(gl.TRIANGLES, indices.length, gl.UNSIGNED_SHORT, 0);
    },
    dispose,
  };
}
