class Plain { constructor(a) { this.a = a; } go() { return 1; } }
class Bare { x = 1; }
class Sub extends Plain { static make() { return new Sub(2); } }
function Old(a) { this.a = a; }
const arrow = async (x) => x, obj = { method() { return 1; }, get prop() { return 1; }, plain: function (q) { return q; }, ['c' + (1)]() { return 3; } };
function* gen() { yield 1; }
window.held = [new Plain(1), new Bare(), Sub.make(), new Old(1), gen(), arrow, obj, { literal: 1 }, [1], arrow.bind(null), Object.create(new Plain(3)), Object.create(null), new Proxy({}, {}), Plain, Bare, Sub, Old, gen, obj.method, Plain.prototype.go];
  function indented ( b ) { return b; } held.push(indented, new indented(1));
