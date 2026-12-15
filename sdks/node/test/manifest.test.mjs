import assert from "node:assert/strict";
import { Ajv2020 } from "ajv/dist/2020.js";
import { readFileSync, mkdtempSync, mkdirSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { Corgi, ManifestError, CorgiApiError } from "@whippet/corgi-sdk";

const base = { manifestVersion: "1.0", project: "demo", namespace: "team" };
const validate = extra => Corgi.validate({ ...base, ...extra });
const agent = fields => ({ agents: [{ name: "read", ...fields }] });
const skill = fields => ({ skills: [{ name: "check", ...fields }] });
function temp(t) {
  const dir = mkdtempSync(join(tmpdir(), "manifest-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test("AC15 strict JSON, single YAML document and exact decimal wire values", t => {
  const dir = temp(t);
  function parse(text, ext = "json") {
    const path = join(dir, "manifest." + ext);
    writeFileSync(path, text);
    return Corgi.validate(path);
  }
  const source = JSON.stringify({ ...base, ...agent({ inputSchema: { examples: ["DEC"] } }) });
  for (const ext of ["json", "yaml"]) {
    const m = parse(source.replace('"DEC"', "9007199254740990.1234560, -0, 1e-6, 123400e-4"), ext);
    for (const text of [m.canonical, m.handshake(), m.register([])])
      assert.ok(text.includes("[9007199254740990.123456,0,0.000001,12.34]"));
    for (const bad of ["1e-999", "9007199254740991.000001", "1.00000000000000001", "1e999",
      '"\\ud800"', "0.0000001", '{"x":1,"\\u0078":2}'])
      assert.throws(() => parse(source.replace('"DEC"', bad), ext), ManifestError, bad);
  }
  for (const text of ['{"manifestVersion":"1.0","project":"demo",}', '{"project":"demo","manifestVersion":"1.0"}{}',
    '{"manifestVersion":"1.0","project":"demo","project":"other"}', Buffer.of(0xff)])
    assert.throws(() => parse(text), ManifestError);
  const header = 'manifestVersion: "1.0"\nproject: demo\n';
  for (const value of ["&a string", "*a", "!local value", "!!str x", ".inf", ".NaN", "0x10",
    "{<<: {x: 1}}", "{3: v}", "{x: 1, x: 2}", "x\n---\n" + header])
    assert.throws(() => parse(header + "agents: [{name: read, inputSchema: {default: " + value + "}}]", "yaml"), ManifestError);
  assert.throws(() => parse(header + "---\n" + header, "yaml"), ManifestError);
});

test("AC15 file containment, explicit programmatic root, raw text and redaction", t => {
  const dir = temp(t);
  const root = join(dir, "assets");
  mkdirSync(root);
  const text = "\uFEFF摘要\r\n e\u0301 ";
  writeFileSync(join(root, "doc"), text);
  writeFileSync(join(dir, "outside"), "private");
  symlinkSync("doc", join(root, "alias"));
  symlinkSync("../outside", join(root, "escape"));
  const expected = validate(skill({ content: text }));
  const path = join(dir, "demo.json");
  writeFileSync(path, JSON.stringify({ ...base, ...skill({ file:"assets/alias" }) }));
  assert.equal(Corgi.validate({ path, resourceRoot: root }).manifestHash, expected.manifestHash);
  const local = file => Corgi.validate({ manifest: { ...base, ...skill({ file }) }, resourceRoot: root });
  assert.equal(local("doc").manifestHash, expected.manifestHash);
  assert.throws(() => validate(skill({ file:"doc" })), ManifestError);
  writeFileSync(join(root, "bad"), Buffer.of(255));
  writeFileSync(join(root, "huge"), "a".repeat(32769));
  for (const file of ["escape","../outside","/outside","bad","huge",".","https://example.invalid","C:\\x","absent"]) {
    assert.throws(() => local(file), e => e instanceof CorgiApiError && !e.retryable &&
      e.category === "ConfigurationError" && !e.message.includes(dir) && !e.message.includes("private"));
  }
});

test("AC15 draft 2020-12, logical uniqueness, dependencies and strict versions", () => {
  const x = { name:"check", content:"x" };
  const ref = { name:"team.check" };
  const cycle = {};
  cycle.next = cycle;
  for (const extra of [
    {manifestVersion:1}, {manifestVersion:"1.1"}, {project:"No"}, {project:{slug:"demo"}},
    {accessClient:"missing-prefix"}, {namespace:"platform.sub"}, {namespace:"system"}, {namespace:"corgi"},
    skill({content:"#!/bin/sh"}), skill({content:"<script>"}),
    {apiKey:"no"}, {skills:[x,x]}, {agents:[{name:"read"},{name:"read",required:false}]},
    skill({content:"x",file:"x"}), skill({content:"x",version:"^1.2.3"}), skill({content:"x",requiredSkills:[ref]}),
    {skills:[{...x,harnesses:["team.check"]}], harnesses:[{...x,requiredSkills:[ref]}]},
    agent({requiredSkills:[ref],optionalSkills:[{...ref,revision:2}]}),
    agent({requiredSkills:[{...ref,version:"1.0.0",revision:1}]}), agent({bindingId:"bind_a"}),
    agent({bindingRevision:1}), agent({bindingRevision:1,bindingId:"bind_a",preferredAgent:"a"}),
    agent({requiredTools:["same","same"]}), agent({inputSchema:{type:"bad"}}),
    agent({inputSchema:{properties:{x:{$ref:"https://example.invalid/x"}}}}),
    agent({outputSchema:{$ref:"#/missing"}}), skill({content:"a",parameters:{minimum:"x"}}),
    agent({inputSchema:{default:cycle}}), agent({inputSchema:{default:NaN}}),
    agent({inputSchema:{default:undefined}}), agent({inputSchema:{default:new Date()}}),
  ]) assert.throws(() => validate(extra), ManifestError);
  assert.doesNotThrow(() => validate(agent({inputSchema:{$defs:{s:{type:"string"}}, $ref:"#/$defs/s"},
    optionalSkills:["platform.missing"], requiredSkills:[{...ref,version:"^0.0.0"}]})));
});

test("AC15 projection keeps order, sends only requested bodies and binds hashes", () => {
  const def = {name:"check",content:"body",version:"1.2.3", requiredTools:["z","a"], parameters:{default:null}};
  const input = { ...base, accessClient:"ac_demo", skills:[def], harnesses:[{name:"check",content:"other"}],
    ...agent({requiredSkills:[{name:"team.check"}],harnesses:["team.check","team.other"]}) };
  const m = Corgi.validate(input);
  const hello = JSON.parse(m.handshake("hybrid"));
  assert.equal(hello.ref, "demo");
  assert.equal(hello.source, "hybrid");
  assert.equal(hello.agents[0].required, true);
  assert.deepEqual(hello.agents[0].requiredSkills, ["team.check"]);
  assert.deepEqual(Object.keys(hello.resources[0]).sort(), ["contentHash","kind","name"]);
  assert.equal(hello.accessClient, "ac_demo");
  def.content = "changed";
  const sub = JSON.parse(m.register([hello.resources[0]]));
  const { components } = JSON.parse(readFileSync(
    new URL("../../../contracts/openapi-consumer-registration.json", import.meta.url), "utf8"));
  const ajv = new Ajv2020({strict:false});
  for (const [type, value] of [["ProjectRequest", hello], ["Register", sub]]) {
    const verify = ajv.compile({ components, $ref: "#/components/schemas/" + type });
    assert.ok(verify(value), ajv.errorsText(verify.errors));
  }
  assert.equal(sub.project, "demo");
  assert.deepEqual(sub.resources[0], {...def,...hello.resources[0],content:"body"});
  assert.deepEqual(sub.resources[1], hello.resources[1]);
  assert.throws(() => m.register([...m.resources,...m.resources]), ManifestError);
  assert.throws(() => m.register(Corgi.validate(input).resources), ManifestError);
  def.content = "body";
  def.version = "2.0.0";
  def.requiredTools.reverse();
  assert.equal(Corgi.validate(input).manifestHash, m.manifestHash);
  input.agents[0].harnesses.reverse();
  assert.notEqual(Corgi.validate(input).manifestHash, m.manifestHash);
});

test("AC15 inclusive counts and UTF-8 limits before and after expansion and defaults", t => {
  const dir = temp(t);
  const path = join(dir,"limit.json");
  const full = { ...base };
  for (const [key, count] of [["skills",200],["agents",100],["harnesses",50]]) {
    full[key] = Array.from({length:count}, (_,i) => ({name:"item-"+i,...(key==="agents"?{required:true}:{content:"x"})}));
    assert.throws(() => validate({[key]:[...full[key], {...full[key][0],name:"extra"}]}), ManifestError);
  }
  let left = 2097152 - Buffer.byteLength(JSON.stringify(full));
  for (const item of full.skills) {
    const n = Math.min(32767,left);
    item.content += "x".repeat(n);
    left -= n;
  }
  const raw = JSON.stringify(full);
  assert.equal(Buffer.byteLength(raw),2097152);
  writeFileSync(path,raw);
  assert.equal(Corgi.validate(path).resources.length,250);
  writeFileSync(path,raw+" ");
  assert.throws(() => Corgi.validate(path), {code:"payload_too_large"});
  full.harnesses[0].content += "a";
  assert.throws(() => Corgi.validate(full), {code:"payload_too_large"});
  delete full.agents[0].required;
  assert.throws(() => Corgi.validate(full), {code:"payload_too_large"});
  const text = "字".repeat(10922)+"ab";
  assert.doesNotThrow(() => validate(skill({content:text})));
  assert.throws(() => validate(skill({content:text+"a"})), {code:"payload_too_large"});
  writeFileSync(join(dir,"body"),text);
  writeFileSync(path,JSON.stringify({...base,skills:full.skills.slice(0,64).map(({name})=>({name,file:"body"}))}));
  assert.throws(() => Corgi.validate(path), {code:"payload_too_large"});
});
