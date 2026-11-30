const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const script=name=>fs.readFileSync(path.join(__dirname,'../templates',name),'utf8').match(/<script>([\s\S]*?)<\/script>/)[1];

test('fine ruler draws the waveform and only markers in its source-time window',()=>{
 const strokes=[];let current=[];
 const ctx={setTransform(){},clearRect(){},beginPath(){current=[]},moveTo(x,y){current.push([x,y])},lineTo(x,y){current.push([x,y])},stroke(){strokes.push({color:this.strokeStyle,points:current})},fillText(){}};
 const context={window:{devicePixelRatio:2},document:{documentElement:{}},getComputedStyle:()=>({getPropertyValue:()=>''})};vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 context.drawProductionPlayerRuler({getBoundingClientRect:()=>({width:100,height:62})},{getContext:()=>ctx},7500,10000,[],{stepMs:100,peaks:Array(100).fill(.2)},[{atMs:7500,kind:'ad'},{atMs:100,kind:'out'}]);
 assert(strokes.some(s=>s.color==='#6ea8fe'&&s.points.length>100));
 assert(strokes.some(s=>s.color==='#efbb61'&&s.points[0][0]===50));
 assert(!strokes.some(s=>s.color==='#ff6b70'));
});

class Element{
 constructor(){this.children=[];this.selectors=new Map();this.value='';this.classList={add(){},remove(){}}}
 querySelector(key){if(!this.selectors.has(key))this.selectors.set(key,new Element());return this.selectors.get(key)}
 append(...nodes){this.children.push(...nodes)} appendChild(n){this.children.push(n)} replaceChildren(){this.children=[]} setAttribute(){}
}
test('late analysis for another source cannot overwrite transcript or waveform',async()=>{
 const pending=[],waveforms=[];
 const context={document:{createElement:()=>new Element()},URLSearchParams,setTimeout(){return 1},clearTimeout(){},fetch:()=>new Promise(resolve=>pending.push(resolve))};
 vm.createContext(context);vm.runInContext(script('production_analysis.html'),context);
 const root=new Element(),player={timecode:String,seek(){},setAnalysis:data=>waveforms.push(data),ready:()=>true,currentTime:()=>0};
 const editor=context.createProductionAudioAnalysis({player,csrf:'test'});
 editor.load('atx22/recordings/old.mp4');editor.load('atx22/recordings/new.mp4');
 const data=source=>({status:'finished',analysis:{source,durationMs:10000,transcriptStatus:'complete',segments:[{startMs:100,endMs:200,text:source}],suggestions:[]}});
 pending[1]({ok:true,json:async()=>data('new')});await new Promise(setImmediate);
 pending[0]({ok:true,json:async()=>data('old')});await new Promise(setImmediate);
 assert.equal(waveforms.at(-1).source,'new');
 assert.equal(root.querySelector('.transcript-list').children.length,0);
});

test('subtitle position follows the source clock smoothly and hides long silent gaps',()=>{
 const context={};vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 const words=[{startMs:100,endMs:400},{startMs:500,endMs:800},{startMs:3000,endMs:3300}];
 assert.equal(context.productionSubtitlePosition(words,0),null);
 assert.equal(context.productionSubtitlePosition(words,100).index,0);
 assert.equal(context.productionSubtitlePosition(words,300).progress,.5);
 assert.equal(context.productionSubtitlePosition(words,600).index,1);
 assert.equal(context.productionSubtitlePosition(words,1800),null);
 assert.equal(context.productionSubtitlePosition(words,3100).index,2);
 assert.equal(context.productionSubtitlePosition(words,4000),null);
});
