import {test} from 'node:test'
import assert from 'node:assert/strict'
import {readSnapshot, stateFor, change, latest} from './usage.mjs'

const now = Date.UTC(2026,11,13,10)
const at = (now-Date.UTC(2001,0,1))/1000
const row = {group:'',label:'Weekly',percent:9,reset:at+600}
const snapshot = (...rows) => readSnapshot({at,rows},now)
const state = patch => stateFor(snapshot({...row,...patch}).rows[0],now)
test('Swift reference dates and a whitelisted data shape',()=>{
  const data=snapshot({...row,secret:'discard'})
  assert.equal(data.at,now)
  assert.equal(data.rows[0].reset,now+600000)
  assert(!JSON.stringify(data).includes('discard'))
})
test('expired and stale rows never trigger actions',()=>{
  assert.equal(state({reset:at}),'Expired')
  assert.equal(state({updatedAt:at-601}),'Stale')
  assert.equal(state({updatedAt:at-600}),'Low')
})
test('boundary values and hard exhaustion',()=>{
  for (const [percent,status] of [[11,'Available'],[10,'Low'],[5,'Prepare handoff'],[0,'Exhausted']])
    assert.equal(state({percent}),status)
})
test('a count is never treated as a percentage',()=>{
  assert.equal(state({percent:null,count:3}),'Count')
  assert.equal(state({percent:null,count:0}),'Exhausted')
})
test('malformed, ambiguous or future data is rejected',()=>{
  for(const patch of [{count:1},{percent:null},{percent:-1},{percent:101},{percent:'0'},{reset:'bad'},{label:''},{updatedAt:at+61}])
    assert.throws(()=>snapshot({...row,...patch}))
  assert.throws(()=>readSnapshot({at:at+61,rows:[]},now))
  assert.throws(()=>snapshot(row,row))
  assert.deepEqual(snapshot().rows,[])
})
test('late snapshots cannot undo newer readings',()=>{
  const first=snapshot(row)
  const second=readSnapshot({at:at+1,rows:[]},now)
  assert.equal(latest(second,first),second)
  assert.equal(latest(first,second),second)
})
test('compare matching periods and units only',()=>{
  const old=snapshot(row).rows[0]
  const newer=patch=>snapshot({...row,percent:5,updatedAt:at+1,...patch}).rows[0]
  assert.equal(change(newer({}),old),-4)
  for(const patch of [{group:'other'},{label:'Monthly'},{reset:at+700},{percent:null,count:5},{updatedAt:at}])
    assert.equal(change(newer(patch),old),null)
})
