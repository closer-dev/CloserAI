// Closed, twisted glass tube. Sweep the profile around a (2,3) torus knot.
const vertexShader = `
  attribute vec2 position;
  uniform float time;
  uniform vec2 tilt;
  varying vec3 normal;
  varying vec3 point;
  varying vec3 tangent;
  varying float phase;

  mat2 turn(float angle) {
    float s = sin(angle), c = cos(angle);
    return mat2(c, s, -s, c);
  }

  vec3 path(float t) {
    float k = t * 3.0;
    float w = 0.477 + 0.215*cos(k);
    vec3 p = vec3(cos(t*2.), sin(t*2.), 0.0)*w;
    p.z = 0.266*sin(k);
    p.xy = turn(-0.52 + 0.17*time) * p.xy;
    p.yz = turn(0.38*sin(time*0.61+0.65)+tilt.y) * p.yz;
    p.zx = turn(0.44*cos(time*0.38)+tilt.x) * p.zx;
    return p;
  }

  void main() {
    float t = position.x;
    float s = position.y;
    phase = t;
    vec3 center = path(t);
    tangent = normalize(path(t+0.002)-path(t-0.002));
    vec3 a = normalize(cross(tangent,vec3(0.,0.,1.)));
    vec3 b = cross(tangent,a);
    vec2 profile = vec2(cos(s),sin(s));
    float twist = t*2.+0.45*time;
    vec2 offset = turn(twist)*(profile*vec2(.267,.151));
    vec2 n = turn(twist)*(profile/vec2(.267,.151));
    normal = normalize(n.x*a+n.y*b);
    point = center+a*offset.x+b*offset.y;
    gl_Position = vec4(point.xy,-point.z,1.0);
  }
`;

const fragmentShader = `
  precision highp float;
  varying vec3 normal;
  varying vec3 point;
  varying vec3 tangent;
  varying float phase;

  float band(float v, float width) {
    return exp(-v*v/(width*width));
  }

  void main() {
    float rib = phase*282.;
    float wave = sin(rib);
    vec3 n = normalize(normal + tangent*wave*.11);
    vec3 r = reflect(vec3(0.,0.,-1.),n);
    float rim = pow(1.-abs(n.z),2.);
    float sky = r.y + 0.29*r.x - 0.15*r.z;
    float side = r.x - 0.17*r.y;
    float diffuse = smoothstep(-.85,.89,dot(n,normalize(vec3(-.45,.82,.12))));
    vec3 blue = vec3(.045,.13,.84);
    vec3 ice = vec3(.76,.955,1.);
    vec3 pearl = vec3(.985,.98,1.);
    vec3 color = mix(vec3(.05,.04,.37),blue,diffuse);
    color = mix(color,ice,0.98*smoothstep(.13,.97,sky));
    color = mix(color,vec3(.26,.74,1.),0.63*band(side+.82,.18));
    color = mix(color,vec3(.74,.54,1.),0.86*band(side-.78,.17));
    color += vec3(.28,.47,.74)*band(sky+.76,.12);
    color += pearl*(.68*band(sky-.61,.078)+.77*band(side-.88,.05));
    color += ice*(.58*band(sky+.43,.05)+.63*band(side+.65,.036));
    color = mix(color,pearl,.5*rim);
    color *= .94+.09*cos(rib);
    color *= .38+.62*smoothstep(-.43,.26,point.z);
    color += vec3(.15,.24,.4)*rim;
    gl_FragColor = vec4(color,1.);
  }
`;

function tube() {
  const rings = 420, sides = 86;
  const vertices = new Float32Array((rings + 1) * sides * 2);
  const indices = new Uint16Array(rings * sides * 6);
  for (let i = 0; i <= rings; i++) {
    for (let j = 0; j < sides; j++) {
      const a = i * sides + j;
      const b = i * sides + (j + 1) % sides;
      vertices[2 * a] = 2 * Math.PI * i / rings;
      vertices[2 * a + 1] = 2 * Math.PI * j / sides;
      if (i < rings) indices.set([a, b, a + sides, b, b + sides, a + sides], a * 6);
    }
  }
  return { vertices, indices };
}

export function createGlass(canvas: HTMLCanvasElement) {
  const gl = canvas.getContext("webgl", { alpha: true, antialias: true, powerPreference: "low-power" });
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
  const { vertices, indices } = tube();
  gl.bindBuffer(gl.ARRAY_BUFFER, positions);
  gl.bufferData(gl.ARRAY_BUFFER, vertices, gl.STATIC_DRAW);
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, triangles);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, indices, gl.STATIC_DRAW);
  const position = gl.getAttribLocation(program, "position");
  gl.enableVertexAttribArray(position);
  gl.vertexAttribPointer(position, 2, gl.FLOAT, false, 0, 0);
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
