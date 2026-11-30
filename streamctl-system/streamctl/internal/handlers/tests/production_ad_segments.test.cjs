const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const context=vm.createContext({});
const html=fs.readFileSync(path.join(__dirname,'../templates/production_cut_segments.html'),'utf8');
vm.runInContext(html.match(/<script>([\s\S]*?)<\/script>/)[1],context);
const ads=vm.runInContext('productionAdSegments',context);
const source='atx22/recordings/talk.mp4';
const cut=(a=0,b=900000,src=source)=>({source:src,sourceType:'video',inMs:a,outMs:b,inSet:true,outSet:true});

test('P splits a source without losing a millisecond and deletion rejoins it',()=>{
 const ranges=[cut()];const result=ads.place(ranges,0,source,300000);
 assert.equal(result.changed,true);assert.equal(ranges.length,3);
 assert.equal(ranges[0].outMs,300000);assert.equal(ranges[2].inMs,300000);
 assert.equal(ranges[1].isAd,true);assert.equal(ranges[1].source,'');
 assert.equal(ads.boundary(ranges,1).atMs,300000);
 const removed=ads.remove(ranges,1);assert.equal(removed.joined,true);
 assert.deepEqual(ranges,[cut()]);
});

test('placing within two minutes moves the existing slot and preserves chosen ad media',()=>{
 const ranges=[cut()];ads.place(ranges,0,source,300000);
 Object.assign(ranges[1],{source:'atx22/recordings/ad.mp4',inMs:100,outMs:30100,inSet:true,outSet:true});
 const ad=ranges[1];const result=ads.place(ranges,2,source,419999);
 assert.equal(result.moved,true);assert.equal(ranges.length,3);assert.equal(ranges[1],ad);
 assert.equal(ranges[0].outMs,419999);assert.equal(ranges[2].inMs,419999);
 ads.place(ranges,2,source,419999);assert.equal(ranges.length,3);
 assert.equal(ads.remove(ranges,1).joined,true);assert.deepEqual(ranges,[cut()]);
});

test('distant ads remain separate and can each be removed in either order',()=>{
 for(const first of [1,3]){
  const ranges=[cut()];ads.place(ranges,0,source,200000);ads.place(ranges,2,source,600000);
  assert.equal(ranges.length,5);ads.remove(ranges,first);assert.equal(ranges.length,3);
  ads.remove(ranges,1);assert.deepEqual(ranges,[cut()]);
 }
});

test('invalid placement and edited noncontiguous neighbors never restore trimmed footage',()=>{
 const ranges=[cut()];for(const at of [-1,0,900000,NaN])assert.equal(ads.place(ranges,0,source,at).changed,false);
 ads.place(ranges,0,source,300000);ranges[2].inMs=310000;
 assert.equal(ads.place(ranges,2,source,320000).changed,false);
 assert.equal(ads.remove(ranges,1).joined,false);assert.equal(ranges.length,2);
 assert.equal(ranges[0].outMs,300000);assert.equal(ranges[1].inMs,310000);
});

test('the same source timestamp in a different recording does not move an ad',()=>{
 const ranges=[cut(),cut(0,900000,'atx22/recordings/other.mp4')];ads.place(ranges,0,source,300000);
 ads.place(ranges,3,'atx22/recordings/other.mp4',350000);
 assert.equal(ranges.length,6);assert.equal(ranges.filter(r=>r.isAd).length,2);
});
