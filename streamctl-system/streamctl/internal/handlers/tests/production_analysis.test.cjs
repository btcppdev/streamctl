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

test('ad markers replace coincident In/Out marks while outer marks remain',()=>{
 const context={};vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 const result=context.productionVisibleTimelineMarkers([{atMs:0,kind:'in'},{atMs:500,kind:'out'},{atMs:500,kind:'ad'},{atMs:500,kind:'in'},{atMs:1000,kind:'out'}]);
 assert.deepEqual(Array.from(result,m=>`${m.kind}:${m.atMs}`),['in:0','ad:500','out:1000']);
});

test('paragraph overlay seeks by word, supports Escape, and clears on a source change',()=>{
 function node(){return {children:[],attrs:{},textContent:'',append(...nodes){this.children.push(...nodes)},appendChild(n){this.children.push(n)},setAttribute(k,v){this.attrs[k]=v},removeAttribute(k){delete this.attrs[k]},focus(){this.focused=true},scrollIntoView(){}}}
 const content=node(),close=node(),panel=node(),toggle=node(),search=node(),count=node(),prev=node(),next=node();const controls={'.media-preview-transcript-body':content,'[data-close-transcript]':close,'[data-transcript-search]':search,'[data-transcript-count]':count,'[data-transcript-prev]':prev,'[data-transcript-next]':next};panel.querySelector=s=>controls[s];
 const context={document:{createElement:node,createDocumentFragment:node,createTextNode:text=>({textContent:text})}};
 vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 const seeks=[];let pauses=0;
 const overlay=context.createProductionTranscriptOverlay(panel,toggle,{seek:at=>seeks.push(at),pause:()=>pauses++,timecode:String});
 overlay.setSegments([{startMs:0,endMs:1000,words:[{text:'Hello',startMs:0,endMs:300},{text:'world.',startMs:500,endMs:1000}]},{startMs:4500,endMs:5000,text:'Next paragraph.'}]);
 overlay.draw(600);toggle.onclick();assert.equal(panel.hidden,false);assert.equal(pauses,0);
 const paragraphs=content.children[0].children;assert.equal(paragraphs.length,2);
 const word=paragraphs[0].children[2];assert.equal(word.textContent,'world.');assert.equal(word.attrs['aria-current'],'true');word.onclick();assert.deepEqual(seeks,[500]);
 search.value='WORLD';search.oninput();assert.equal(count.textContent,'1 / 1');assert.equal(word.attrs['data-search-match'],'');assert.equal(word.attrs['data-search-current'],'');assert.deepEqual(seeks,[500]);
 search.value='<script>';search.oninput();assert.equal(count.textContent,'No matches');assert.equal(next.disabled,true);assert.equal(word.attrs['data-search-match'],undefined);
 search.value='';search.oninput();assert.equal(count.textContent,'');
 panel.onkeydown({key:'Escape',stopPropagation(){},preventDefault(){}});assert.equal(panel.hidden,true);assert.equal(toggle.focused,true);
 overlay.setSegments([]);assert.equal(toggle.hidden,true);assert.equal(panel.hidden,true);assert.equal(content.textContent,'');
});

test('subtitle motion averages abrupt speed changes without delaying source-clock seeks',()=>{
 const context={};vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 const steady=Array.from({length:8},(_,i)=>({startMs:i*500,endMs:i*500+400})),centers=steady.map((_,i)=>i*50+25);
 assert(Math.abs(context.productionSubtitleOffset(steady,centers,1100,2)-135)<1e-8);
 const words=[{startMs:0,endMs:80},{startMs:100,endMs:900},{startMs:1000,endMs:1300}],x=[0,100,150];
 const offset=t=>context.productionSubtitleOffset(words,x,t,context.productionSubtitlePosition(words,t).index);
 const before=offset(100)-offset(99),after=offset(101)-offset(100);
 assert(Math.abs(before-after)<.01,'word transition should not abruptly change scrolling speed');
});

test('click targets track the rendered subtitle words and seek to their timestamps',()=>{
 const drawn=[],seeks=[],targets={children:[],appendChild(node){this.children.push(node)}};
 const ctx={setTransform(){},clearRect(){},measureText:text=>({width:text.length*8}),fillText(text,x){drawn.push({text,x})}};
 const canvas={getContext:()=>ctx},root={hidden:true,querySelector:s=>s==='canvas'?canvas:targets,getBoundingClientRect:()=>({width:600,height:48})};
 const toggle={setAttribute(){}};
 const context={window:{devicePixelRatio:1,matchMedia:()=>({matches:false})},document:{createElement:()=>({style:{},attrs:{},setAttribute(k,v){this.attrs[k]=v},remove(){},setPointerCapture(){}})}};
 vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 const ribbon=context.createProductionSubtitleRibbon(root,toggle,{seek:at=>seeks.push(at),timecode:String});
 ribbon.setSegments([{words:[{text:'Hello',startMs:0,endMs:400},{text:'world',startMs:500,endMs:900}]}]);ribbon.draw(200);
 const target=targets.children.find(n=>n.textContent==='world'),word=drawn.find(w=>w.text==='world');
 assert(Math.abs(parseFloat(target.style.left)+parseFloat(target.style.width)/2-word.x)<1e-8);
 target.onclick();assert.deepEqual(seeks,[500]);
 assert.equal(root.hidden,false);assert.match(target.attrs['aria-label'],/world.*500/);
});

test('enabled subtitle ribbon stays visible before speech, throughout pauses, and after speech',()=>{
 const targets={textContent:''},root={hidden:true,querySelector:s=>s==='canvas'?{}:targets,getBoundingClientRect:()=>({width:0,height:48})},toggle={setAttribute(){}};
 const context={};vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 const ribbon=context.createProductionSubtitleRibbon(root,toggle);
 ribbon.setSegments([{words:[{text:'First',startMs:2000,endMs:2400},{text:'Next',startMs:10000,endMs:10400}]}]);
 for(const at of [0,2000,3000,6000,10000,13000]){ribbon.draw(at);assert.equal(root.hidden,false,`ribbon vanished at ${at}`)}
 toggle.onclick();assert.equal(root.hidden,true);ribbon.draw(14000);assert.equal(root.hidden,true);
 toggle.onclick();assert.equal(root.hidden,false);
 const position=context.productionSubtitlePosition([{startMs:2000,endMs:2400}],6000,true);
 assert.equal(position.index,0);assert.equal(position.speaking,false);
});

test('transcript paragraphs break only at pauses of at least three seconds',()=>{
 const context={};vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 const words=Array.from({length:130},(_,i)=>({text:'Sentence.',startMs:i*1000,endMs:i*1000+200}));
 assert.equal(context.productionTranscriptParagraphs(words).length,1,'word count and punctuation must not insert breaks');
 const end=words.at(-1).endMs;
 words.push({text:'Short pause.',startMs:end+2999,endMs:end+3400});
 assert.equal(context.productionTranscriptParagraphs(words).length,1);
 words.push({text:'Long pause.',startMs:end+6400,endMs:end+6800});
 const paragraphs=context.productionTranscriptParagraphs(words);
 assert.equal(paragraphs.length,2);assert.equal(paragraphs[0].length,131);assert.equal(paragraphs[1][0].text,'Long pause.');
});

test('transcript search matches literal phrases across words, ignores case and wraps results',()=>{
 const context={};vm.createContext(context);vm.runInContext(script('production_media_preview.html'),context);
 const words=['Bitcoin','Core,','bitcoin','core,','<script>','a.b','axb'].map(text=>({text}));
 const matches=(query)=>Array.from(context.productionTranscriptMatches(words,query),m=>Array.from(m));
 assert.deepEqual(matches(' BITCOIN   core '),[[0,1],[2,3]]);
 assert.deepEqual(matches('a.b'),[[5]]);assert.deepEqual(matches('<script>'),[[4]]);
 assert.deepEqual(matches(''),[]);assert.deepEqual(matches('missing'),[]);
});
