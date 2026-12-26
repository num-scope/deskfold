// 由 macOS 的 JavaScript for Automation 执行，用户数据通过标准输入传递，避免拼入脚本源码
ObjC.import('Foundation')
// run 读取一次 JSON 请求，根据是否提供 entry 采集或恢复应用现场，并向调用方返回 JSON
function run(){
  const bytes = $.NSFileHandle.fileHandleWithStandardInput.readDataToEndOfFile
  const input = JSON.parse(ObjC.unwrap($.NSString.alloc.initWithDataEncoding(bytes,$.NSUTF8StringEncoding)))
  if (input.check) return JSON.stringify({ok:true})
  const app=Application(input.bundle)
  const chrome=input.bundle==="com.google.Chrome"
  // tryGet 在应用拒绝访问属性或窗口已关闭时返回调用方提供的后备值
  function tryGet(fn,alt){try{return fn()}catch(e){return alt}}

  // label 读取窗口名称，应用未提供名称时返回空字符串
  function label(w){return tryGet(()=>w.name(),"")}
  // wid 将应用提供的窗口或会话编号统一转换为字符串，便于与已保存的标识比较
  function wid(w){return tryGet(()=>String(w.id()),"")}

  // frame 将应用的窗口边界转换为整数坐标，无法读取时返回空布局
  function frame(w){
    const b=tryGet(()=>w.bounds(),null)
    return b?{X:Math.round(b.x),Y:Math.round(b.y),W:Math.round(b.width),H:Math.round(b.height)}:{}
  }

  // tabURL 读取标签页地址，无法访问时返回空串供后续过滤
  function tabURL(tab){return tryGet(()=>tab.url(),"")}
  // normal 只接受 Chrome 的普通窗口，其他应用直接通过
  function normal(w){return !chrome || tryGet(()=>w.mode()==="normal",false)}
  if(input.entry){
    const entry=input.entry
    if(entry.Kind==="terminal"||entry.Kind==="folder"){
      const id=entry.Anchor.slice(entry.Anchor.indexOf(":")+1)
      let focused=false
      if(!app.running())return JSON.stringify({Focused:false})
      if(input.bundle==="com.apple.finder"){
        for(const w of app.finderWindows())if(wid(w)===id){
          focused=tryGet(()=>{w.index=1;return true},false)
          break
        }
      }else if(input.bundle==="com.mitchellh.ghostty"){
        for(const t of app.terminals())if(wid(t)===id){
          focused=tryGet(()=>{app.focus(t);return true},false)
          break
        }
      }else if(input.bundle==="com.apple.Terminal"){
        for(const w of app.windows())for(const tab of w.tabs())if(tryGet(()=>tab.tty(),"")===id){
          focused=tryGet(()=>{tab.selected=true;w.frontmost=true;return true},false)
          break
        }
      }
      if(focused)app.activate()
      return JSON.stringify({Focused:focused})
    }
    const wasRunning=app.running()
    if(!wasRunning) app.launch()
    const all=app.windows().filter(normal)
    let selected=null,best=0,related=true,localURLs=new Set()
    const targets=new Set(entry.Tabs.map(t=>t.URL))
    const urls=new Set()
    // 只有进程号一致时才信任旧窗口编号，否则按重合网址数量寻找候选窗口
    const savedWindow=entry.Anchor===input.pid+":"+entry.Anchor.split(":").pop() ? entry.Anchor.split(":").pop():""
    for (const w of all){
      const current=w.tabs().map(tabURL)
      for(const url of current)urls.add(url)
      const same=current.filter(v=>targets.has(v)).length
      if(savedWindow && wid(w)===savedWindow){selected=w;best=Infinity;related=true;localURLs=new Set(current)}
      else if(same>best){selected=w;best=same;related=current.every(url=>targets.has(url));localURLs=new Set(current)}
    }
    let added=0,existing=0,skipped=0
    for (const t of entry.Tabs){
      // 跨窗口复用已打开的网址，保留其原位置，避免移动用户已有的标签页
      if(urls.has(t.URL)){existing++;continue}
      try{
        if(!selected||!related){
          if(chrome){
            const win=app.Window()
            app.windows.push(win)
            selected=app.windows[0]
            selected.tabs[0].url=t.URL
          }else{
            const doc=app.Document({url:t.URL})
            app.documents.push(doc)
            selected=app.windows[0]
          }
          related=true
          localURLs=new Set()
        }else{
          selected.tabs.push(app.Tab({url:t.URL}))
        }
        urls.add(t.URL);localURLs.add(t.URL);added++
      }catch(e){skipped++}
    }
    if(!selected)return JSON.stringify({ID:"",Added:added,Reused:existing,Missing:skipped,Layout:false})
    let layout=entry.Frame.W<=0
    // 按网址推断出的窗口若含无关页面，保留它当前的布局
    if(related&&entry.Frame.W>0){
      const b=entry.Frame
      layout=tryGet(()=>{
        selected.bounds={x:b.X,y:b.Y,width:b.W,height:b.H}
        const now=frame(selected)
        return Math.abs(now.W-b.W)<=4 && Math.abs(now.H-b.H)<=4 && Math.abs(now.X-b.X)<=4 && Math.abs(now.Y-b.Y)<=4
      },false)
    }
    const active=entry.Tabs[entry.Active]||entry.Tabs[0]
    const pos=selected.tabs().findIndex(t=>tabURL(t)===active.URL)
    if(pos>=0)tryGet(()=>{if(chrome)selected.activeTabIndex=pos+1;else selected.currentTab=selected.tabs[pos]},null)
    tryGet(()=>{selected.index=1},null)
    app.activate()
    const scattered=Array.from(targets).some(url=>!localURLs.has(url))
    return JSON.stringify({ID:wid(selected),Added:added,Reused:existing,Missing:skipped,Layout:layout,Unrelated:!related,Scattered:scattered})
  }
  if(!app.running())return "[]"
  const rows=[]
  if (input.bundle==="com.apple.finder"){
    for(const w of app.finderWindows()){
      const uri=tryGet(()=>w.target().url(),"")
      if(uri)rows.push({Kind:"folder",Anchor:wid(w),Name:label(w),Target:uri,Frame:frame(w)})
    }
  }else if(input.bundle==="com.mitchellh.ghostty"){
    for(const tab of app.terminals()){
      const path=tryGet(()=>tab.workingDirectory(),"")
      if(path)rows.push({Kind:"terminal",Anchor:wid(tab),Target:path,Name:"Ghostty"})
    }
  }else if(input.bundle==="com.apple.Terminal"){
    for (const w of app.windows())for(const tab of w.tabs()){
      const tty=tryGet(()=>tab.tty(),"")
      if(tty)rows.push({Kind:"terminal",Anchor:tty,Target:tty,Name:"Terminal"})
    }
  }else{
    for(const w of app.windows()){
      if(!normal(w))continue
      const tabs=w.tabs().map(t=>({URL:tabURL(t),Title:tryGet(()=>t.title(),"")}))
      const active=chrome?tryGet(()=>w.activeTabIndex()-1,0):tabs.findIndex(t=>t.URL===tryGet(()=>w.currentTab().url(),""))
      rows.push({Kind:"tabs",Name:chrome?"Chrome":"Safari",Anchor:wid(w),Target:"",Tabs:tabs,Active:Math.max(0,active),Frame:frame(w)})
    }
  }
  return JSON.stringify(rows)
}
