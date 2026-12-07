//go:build ekuma

package ramune

const wasmJS = `(() => {
const H = {
 validate: globalThis.__wasmValidate,
 compileSync: globalThis.__wasmCompileSync,
 compileAsync: globalThis.__wasmCompileAsync,
 prepare: globalThis.__wasmPrepare,
 addImport: globalThis.__wasmAddImport,
 instantiate: globalThis.__wasmInstantiate,
 imports: globalThis.__wasmModuleImports,
 exports: globalThis.__wasmModuleExports,
 customSections: globalThis.__wasmModuleCustomSections,
 newMemory: globalThis.__wasmNewMemory,
 memoryBuffer: globalThis.__wasmMemoryBuffer,
 memoryGrow: globalThis.__wasmMemoryGrow,
 newTable: globalThis.__wasmNewTable,
 tableLength: globalThis.__wasmTableLength,
 tableGet: globalThis.__wasmTableGet,
 tableSet: globalThis.__wasmTableSet,
 tableGrow: globalThis.__wasmTableGrow,
 newGlobal: globalThis.__wasmNewGlobal,
 globalGet: globalThis.__wasmGlobalGet,
 globalSet: globalThis.__wasmGlobalSet,
 invoke: globalThis.__wasmInvoke,
 queueTask: globalThis.__eventLoop.queueTask,
};
const ReflectApply = Reflect.apply;
const StringConcat = Function.prototype.call.bind(String.prototype.concat);
const StringIsWellFormed = Function.prototype.call.bind(String.prototype.isWellFormed);
const slots = new WeakMap();
const cache = new Map();
function unwrap(x) {
 if (Array.isArray(x) && x[0] === 1) throw new errors[x[1]](x[2]);
 if (Array.isArray(x) && x[0] === 0) return x[1];
 return x;
}
function slot(o, kind) {
 const s = slots.get(o);
 if (!s || s.kind !== kind) throw new TypeError(kind + ' brand check failed');
 return s;
}
function def(o,n,v,opts={}) { Object.defineProperty(o,n,{value:v,writable:opts.w??true,enumerable:opts.e??true,configurable:opts.c??true}); }
function nameLen(f,n,l){Object.defineProperty(f,'name',{value:String(n),configurable:true});Object.defineProperty(f,'length',{value:l,configurable:true});return f}
class CompileError extends Error { constructor(m){super(m);this.name='CompileError'} }
class LinkError extends Error { constructor(m){super(m);this.name='LinkError'} }
class RuntimeError extends Error { constructor(m){super(m);this.name='RuntimeError'} }
const errors={compile:CompileError,link:LinkError,runtime:RuntimeError,range:RangeError,type:TypeError};
globalThis.__wasmErrors=errors;
function cached(kind,id,mk){const k=kind+':'+id;let o=cache.get(k);if(!o){o=mk();cache.set(k,o)}return o}
function makeModule(id){return cached('module',id,()=>{const o=Object.create(Module.prototype);slots.set(o,{kind:'module',id});return o})}
function makeMemory(id){return cached('memory',id,()=>{const o=Object.create(Memory.prototype);slots.set(o,{kind:'memory',id});return o})}
function makeTable(id){return cached('table',id,()=>{const o=Object.create(Table.prototype);slots.set(o,{kind:'table',id});return o})}
function makeGlobal(id){return cached('global',id,()=>{const o=Object.create(Global.prototype);slots.set(o,{kind:'global',id});return o})}
function typeName(t){return t==='anyfunc'?'anyfunc':t}
function toBigInt64(v){
 if(typeof v==='bigint')return BigInt.asIntN(64,v);
 if(typeof v==='boolean')return v?1n:0n;
 if(typeof v==='string')return BigInt.asIntN(64,BigInt(v));
 if((typeof v==='object'&&v!==null)||typeof v==='function'){
  let prim;
  const exotic=v[Symbol.toPrimitive];
  if(exotic!==undefined)prim=exotic.call(v,'number');
  else{
   const valueOf=v.valueOf;
   if(typeof valueOf==='function')prim=valueOf.call(v);
   if((typeof prim==='object'&&prim!==null)||prim===undefined){
    const toString=v.toString;
    if(typeof toString==='function')prim=toString.call(v);
   }
  }
  if((typeof prim==='object'&&prim!==null)||prim===undefined)throw new TypeError('cannot convert object to BigInt');
  return toBigInt64(prim);
 }
 throw new TypeError('i64 requires a value convertible to BigInt');
}
function convIn(v,t){
 switch(t){
 case 'i32': return v|0;
 case 'i64': return toBigInt64(v);
 case 'f32': return Math.fround(+v);
 case 'f64': return +v;
 case 'externref': return v;
 case 'anyfunc':
 case 'funcref':
   if(v===null)return null;
   if(slots.get(v)?.kind==='function')return {id:slots.get(v).id};
   throw new TypeError('funcref must be null or an exported function');
 case 'v128': throw new TypeError('v128 cannot cross the JavaScript boundary');
 }
 return v;
}
function convOut(v,t){return v}
function makeFunction(id,params,results,index){return cached('function',id,()=>{
 const token={id};
 function f(...args){
  if(args.length!==params.length) throw new TypeError('wrong number of arguments');
  const vals=args.map((x,i)=>convIn(x,params[i]));
  const out=unwrap(H.invoke(id,vals));
  if(results.length===0)return undefined;
  if(results.length===1)return convOut(out[0],results[0]);
  return out.map((x,i)=>convOut(x,results[i]));
 }
 Object.defineProperty(f,'prototype',{value:undefined,writable:true});
 nameLen(f,index,params.length);
 slots.set(f,{kind:'function',id});
 Object.defineProperty(f,'id',{value:id,enumerable:false});
 return f;
})}
globalThis.__wasmMake=(kind,id)=>{
 if(kind==='module')return makeModule(id);
 if(kind==='memory')return makeMemory(id);
 if(kind==='table')return makeTable(id);
 if(kind==='global')return makeGlobal(id);
 return makeFunction(id,[],[],0);
};
function bytesArg(x){ if(x===undefined) throw new TypeError('missing bytes'); return x }
class Module {
 constructor(bytes){
  bytes=bytesArg(bytes);
  const id=unwrap(H.compileSync(bytes));
  slots.set(this,{kind:'module',id});
 }
 static exports(module){const s=slot(module,'module');return H.exports(s.id).map(x=>({name:x[0],kind:x[1]}))}
 static imports(module){const s=slot(module,'module');return H.imports(s.id).map(x=>({module:x[0],name:x[1],kind:x[2]}))}
 // sectionName is a DOMString (ToString, which throws for a Symbol). A
 // section's name is decoded from UTF-8, so it never equals a string with a
 // lone surrogate, which the Go side would see as U+FFFD.
 static customSections(module,name){if(arguments.length<2)throw new TypeError('name is required');const s=slot(module,'module');name=StringConcat('',name);if(!StringIsWellFormed(name))return [];return H.customSections(s.id,name)}
}
Object.defineProperty(Module,'length',{value:1});
// The steps of "run a host function" after the call: a single result is
// converted as it is; several come from iterating the returned value to the
// end (GetMethod, GetIteratorFromMethod, which reads next once, and
// IteratorToList), and only then are they counted and converted.
// https://webassembly.github.io/spec/js-api/#run-a-host-function
function isObject(v){return (typeof v==='object'&&v!==null)||typeof v==='function'}
function iterableToList(r){
 const method=r===undefined||r===null?undefined:r[Symbol.iterator];
 if(method===undefined||method===null)throw new TypeError('the results of a host function with several results must be iterable');
 if(typeof method!=='function')throw new TypeError('Symbol.iterator of the results is not a function');
 const it=ReflectApply(method,r,[]);
 if(!isObject(it))throw new TypeError('the iterator of the results is not an object');
 const next=it.next;
 const values=[];
 for(;;){
  const n=ReflectApply(next,it,[]);
  if(!isObject(n))throw new TypeError('an iterator result is not an object');
  if(n.done)return values;
  values.push(n.value);
 }
}
function hostWrapper(fn,params,results){
 return function(...args){
  const r=ReflectApply(fn,undefined,args);
  if(results.length===0)return undefined;
  if(results.length===1)return convIn(r,results[0]);
  const values=iterableToList(r);
  if(values.length!==results.length)throw new TypeError('a host function returned '+values.length+' results where '+results.length+' are expected');
  const out=[];for(let i=0;i<results.length;i++)out.push(convIn(values[i],results[i]));
  return out;
 }
}
function readImports(module,importObject){
 const mid=slot(module,'module').id;
 if(importObject===undefined)importObject={};
 if(importObject===null||(typeof importObject!=='object'&&typeof importObject!=='function'))throw new TypeError('imports argument must be an object');
 const token=H.prepare();
 const descs=H.imports(mid);
 for(let i=0;i<descs.length;i++){
  const d=descs[i];
  const mod=importObject[d[0]];
  if(mod===null||(typeof mod!=='object'&&typeof mod!=='function'))throw new TypeError('import module namespace must be an object');
  const v=mod[d[1]];
  let x;
  if(d[2]==='function'){
   const fs=slots.get(v);
   if(fs?.kind==='function')x={id:fs.id};
   else if(typeof v==='function')x=hostWrapper(v,d[3]||[],d[4]||[]);
   else throw new LinkError('import is not callable');
  } else if(d[2]==='memory'){
   if(slots.get(v)?.kind!=='memory')throw new LinkError('import is not a memory');x={id:slots.get(v).id};
  } else if(d[2]==='table'){
   if(slots.get(v)?.kind!=='table')throw new LinkError('import is not a table');x={id:slots.get(v).id};
  } else if(d[2]==='global'){
   if(slots.get(v)?.kind==='global')x={id:slots.get(v).id};
   else {
    const type=d[3]||'f64', mutable=!!d[4];
    const primitive=type==='i64'?typeof v==='bigint':typeof v==='number';
    if(mutable||!primitive)throw new LinkError('global import type mismatch');
    x={id:slot(new Global({value:type,mutable:false},v),'global').id};
   }
  } else throw new LinkError('unsupported import kind');
  const kind={function:0,table:1,memory:2,global:3}[d[2]];
  unwrap(H.addImport(token,i,mid,kind,x));
 }
 return token;
}
function buildExports(desc){
 const exportsObject=Object.create(null);
 for(const x of desc){
  const [name,kind,id,params,results,index]=x;
  if(kind==='function')exportsObject[name]=makeFunction(id,params||[],results||[],index);
  else if(kind==='memory')exportsObject[name]=makeMemory(id);
  else if(kind==='table')exportsObject[name]=makeTable(id);
  else if(kind==='global')exportsObject[name]=makeGlobal(id);
 }
 return Object.freeze(exportsObject);
}
function instantiatePrepared(module,token){
 const packed=unwrap(H.instantiate(slot(module,'module').id,token));
 return [packed[0],buildExports(packed[1])];
}
function instantiateSync(module,importObject={}){
 return instantiatePrepared(module,readImports(module,importObject));
}
class Instance {
 constructor(module,importObject={}){
  slot(module,'module');
  const [iid,exportsObject]=instantiateSync(module,importObject);
  slots.set(this,{kind:'instance',id:iid,exports:exportsObject});
 }
 get exports(){return slot(this,'instance').exports}
}
function u32(v,what){
 v=Number(v);
 if(!Number.isInteger(v)||v<0||v>0xffffffff)throw new TypeError(what+' is out of range');
 return v;
}
function numProp(o,n,required){
 if(!o||typeof o!=='object')throw new TypeError('descriptor must be an object');
 const v=o[n];
 if(v===undefined){if(required)throw new TypeError(n+' is required');return undefined}
 return Number(v);
}
class Memory {
 constructor(desc){
  if(!desc||typeof desc!=='object')throw new TypeError('descriptor must be an object');
  const initialMember=desc.initial;
  if(initialMember===undefined&&desc.minimum===undefined)throw new TypeError('initial is required');
  const initial=u32(initialMember===undefined?desc.minimum:initialMember,'initial');
  const minimumMember=desc.minimum;
  if(initialMember!==undefined&&minimumMember!==undefined)throw new TypeError('initial and minimum conflict');
  const maximumMember=desc.maximum;
  const hasMax=maximumMember!==undefined;
  const maximum=hasMax?u32(maximumMember,'maximum'):0;
  if(hasMax&&initial>maximum)throw new RangeError('initial memory size exceeds maximum');
  const shared=Boolean(desc.shared);
  if(shared&&!hasMax)throw new TypeError('shared memory requires maximum');
  if(shared)throw new TypeError('shared memory cannot be implemented faithfully: Ekuma cannot expose a SharedDataBlock over wazero memory');
  const id=unwrap(H.newMemory(initial,maximum,hasMax));
  slots.set(this,{kind:'memory',id,minimum:initial,maximum:hasMax?maximum:undefined,shared});
 }
 type(){const s=slot(this,'memory');const r={minimum:s.minimum,maximum:s.maximum};if(s.shared!==undefined)r.shared=s.shared;return r}
 get buffer(){return unwrap(H.memoryBuffer(slot(this,'memory').id))}
 grow(delta){const s=slot(this,'memory');return unwrap(H.memoryGrow(s.id,u32(delta,'memory delta')))}
 toFixedLengthBuffer(){slot(this,'memory');return this.buffer}
 toResizableBuffer(){slot(this,'memory');throw new TypeError('resizable memory buffers cannot alias wazero memory through Ekuma')}
}
class Table {
 constructor(desc,value=null){
  if(!desc||typeof desc!=='object')throw new TypeError('descriptor must be an object');
  const elem=String(desc.element);
  if(elem!=='anyfunc'&&elem!=='funcref'&&elem!=='externref')throw new TypeError('invalid table element type');
  const initialMember=desc.initial;
  const minimumMember=desc.minimum;
  if(initialMember!==undefined&&minimumMember!==undefined)throw new TypeError('initial and minimum conflict');
  const initialValue=minimumMember!==undefined?minimumMember:initialMember;
  if(initialValue===undefined)throw new TypeError('initial is required');
  const initial=u32(initialValue,'initial');
  const maximumValue=desc.maximum;
  const hasMax=maximumValue!==undefined;
  const maximum=hasMax?u32(maximumValue,'maximum'):0;
  if(hasMax&&initial>maximum)throw new RangeError('initial table size exceeds maximum');
  const initialFill=convIn(value,elem);
  const id=unwrap(H.newTable(initial,maximum,hasMax,elem));
  slots.set(this,{kind:'table',id,element:elem,minimum:initial,maximum:hasMax?maximum:undefined});
  for(let i=0;i<initial;i++)unwrap(H.tableSet(id,i,initialFill));
 }
 type(){const s=slot(this,'table');return {minimum:s.minimum,maximum:s.maximum,element:s.element}}
 get length(){return unwrap(H.tableLength(slot(this,'table').id))}
 get(i){return unwrap(H.tableGet(slot(this,'table').id,u32(i,'table index')))}
 set(i,v){const s=slot(this,'table');if(arguments.length<2)v=s.element==='anyfunc'||s.element==='funcref'?null:undefined;unwrap(H.tableSet(slot(this,'table').id,u32(i,'table index'),convIn(v,slot(this,'table').element)))}
 grow(delta,v=null){return unwrap(H.tableGrow(slot(this,'table').id,u32(delta,'table delta'),convIn(v,slot(this,'table').element)))}
}
class Global {
 constructor(desc,v){
  if(!desc||typeof desc!=='object')throw new TypeError('descriptor must be an object');
  const mutable=Boolean(desc.mutable);
  const type=String(desc.value);
  if(!['i32','i64','f32','f64','externref','anyfunc','funcref'].includes(type))throw new TypeError('invalid global value type');
  if(v===undefined)v=type==='i64'?0n:type==='externref'?undefined:(type==='anyfunc'||type==='funcref')?null:0;
  const x=convIn(v,type);
  const id=unwrap(H.newGlobal(type,mutable,0,x));
  slots.set(this,{kind:'global',id,type,mutable});
 }
 type(){const s=slot(this,'global');return {mutable:s.mutable,value:s.type}}
 get value(){return H.globalGet(slot(this,'global').id)}
 set value(v){const s=slot(this,'global');if(!s.mutable)throw new TypeError('global is immutable');unwrap(H.globalSet(s.id,convIn(v,s.type)))}
 valueOf(){return H.globalGet(slot(this,'global').id)}
}
Object.defineProperty(Global,'length',{value:1,configurable:true});
class Tag { constructor(){ slots.set(this,{kind:'tag'}) } }
class Exception {
 constructor(tag,args=[],options={}){slot(tag,'tag');slots.set(this,{kind:'exception',args:Array.from(args),trace:!!options.traceStack})}
 getArg(tag,i){slot(tag,'tag');return slot(this,'exception').args[Number(i)]}
 is(tag){try{slot(tag,'tag');return true}catch{return false}}
}
function validate(bytes){return !!unwrap(H.validate(bytes))}
function compile(bytes){
 try{return H.compileAsync(bytes)}catch(e){return Promise.reject(e)}
}
function makeInstance(id,exportsObject){const o=Object.create(Instance.prototype);slots.set(o,{kind:'instance',id,exports:exportsObject});return o}
// https://webassembly.github.io/spec/js-api/#asynchronously-instantiate-a-webassembly-module
// The imports are read before the task is queued.
function instantiateTask(module,token){
 return new Promise((resolve,reject)=>{
  H.queueTask(()=>{
   try{
    const x=instantiatePrepared(module,token);
    resolve(makeInstance(x[0],x[1]));
   }catch(e){reject(e)}
  });
 });
}
// https://webassembly.github.io/spec/js-api/#dom-webassembly-instantiate
function instantiate(source,importObject){
 if(slots.get(source)?.kind==='module'){
  let token;
  try{token=readImports(source,importObject)}catch(e){return Promise.reject(e)}
  return instantiateTask(source,token);
 }
 let compiled;
 try{compiled=compile(bytesArg(source))}catch(e){return Promise.reject(e)}
 // https://webassembly.github.io/spec/js-api/#instantiate-a-promise-of-a-module
 return compiled.then(m=>instantiateTask(m,readImports(m,importObject)).then(instance=>({module:m,instance})));
}
// WebAssembly's interfaces use Web IDL's enumerable operations and
// attributes, while the interface objects on the legacy namespace are not
// enumerable. Class syntax starts with the opposite default for prototype
// methods, so normalize the descriptors here.
for (const [c,n] of [[Module,'WebAssembly.Module'],[Instance,'WebAssembly.Instance'],[Memory,'WebAssembly.Memory'],[Table,'WebAssembly.Table'],[Global,'WebAssembly.Global'],[Tag,'WebAssembly.Tag'],[Exception,'WebAssembly.Exception']]) Object.defineProperty(c.prototype,Symbol.toStringTag,{value:n,configurable:true});
function enumerableMethods(proto,names){
 for(const n of names){
  const d=Object.getOwnPropertyDescriptor(proto,n);
  if(d)Object.defineProperty(proto,n,{...d,enumerable:true});
 }
}
enumerableMethods(Module.prototype,[]);
for(const n of ['exports','imports','customSections'])Object.defineProperty(Module,n,{...Object.getOwnPropertyDescriptor(Module,n),enumerable:true});
enumerableMethods(Instance.prototype,[]);
Object.defineProperty(Instance.prototype,'exports',{...Object.getOwnPropertyDescriptor(Instance.prototype,'exports'),enumerable:true});
enumerableMethods(Memory.prototype,['grow','toFixedLengthBuffer','toResizableBuffer','type']);
Object.defineProperty(Memory.prototype,'buffer',{...Object.getOwnPropertyDescriptor(Memory.prototype,'buffer'),enumerable:true});
enumerableMethods(Table.prototype,['get','set','grow','type']);
Object.defineProperty(Table.prototype,'length',{...Object.getOwnPropertyDescriptor(Table.prototype,'length'),enumerable:true});
Object.defineProperty(Table.prototype.set,'length',{value:1,configurable:true});
enumerableMethods(Global.prototype,['valueOf','type']);
Object.defineProperty(Global.prototype,'value',{...Object.getOwnPropertyDescriptor(Global.prototype,'value'),enumerable:true});
enumerableMethods(Exception.prototype,['getArg','is']);
if(!Object.prototype.hasOwnProperty.call(Exception.prototype,'stack'))Object.defineProperty(Exception.prototype,'stack',{get(){return undefined},configurable:true,enumerable:true});
Object.defineProperty(Tag,'length',{value:1,configurable:true});
Object.defineProperty(Exception,'length',{value:2,configurable:true});
const WA=Object.create(Object.prototype);
for(const [n,v] of [['validate',validate],['compile',compile],['instantiate',instantiate]])def(WA,n,v,{e:true});
for(const [n,v] of Object.entries({Module,Instance,Memory,Table,Global,Tag,Exception,CompileError,LinkError,RuntimeError}))def(WA,n,v,{e:false});
def(WA,'JSTag',new Tag(),{e:false});
nameLen(WA.validate,'validate',1);nameLen(WA.compile,'compile',1);nameLen(WA.instantiate,'instantiate',1);
Object.defineProperty(WA,Symbol.toStringTag,{value:'WebAssembly',configurable:true});
Object.defineProperty(globalThis,'WebAssembly',{value:WA,writable:true,enumerable:false,configurable:true});
// Web API streaming entry points. The detailed Response checks live in the
// backend-neutral WinterTC polyfill; these definitions use the same namespace
// implementation when the polyfill asks for compile/instantiate.
})();`
