import { half } from './blk4.mjs';
const list = [];
export function used(a) { if (a) { list.push(half(a)); } else { list.push(0); } return list; }
export default class { go(a) { return a ? 1 : 2; } }
used(1);
try { await Promise.reject(1); list.push(1); } catch (e) { if (e) { list.push(e); } }
if (list.length > 9) { list.length = 0; }
await 0;
for (let i = 0; i < 2; i++) list.push(() => i);
