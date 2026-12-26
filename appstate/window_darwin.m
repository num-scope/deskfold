#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import "window.h"

// readAX 读取辅助功能属性并将返回值交给 ARC 管理，读取失败时返回 nil
static id readAX(AXUIElementRef el, CFStringRef key){
 CFTypeRef value=NULL;
 if(AXUIElementCopyAttributeValue(el,key,&value)!=kAXErrorSuccess)return nil;
 return CFBridgingRelease(value);
}

// stringAX 将字符串或 URL 属性统一转换为文本，其他类型返回空字符串
static NSString *stringAX(AXUIElementRef w,CFStringRef key){
 id s=readAX(w,key);
 if([s isKindOfClass:[NSURL class]])return [s absoluteString];
 return [s isKindOfClass:[NSString class]]?s:@"";
}

// fileAX 从窗口文档属性中提取本地文件路径，仅接受文件 URL 或绝对路径
static NSString *fileAX(AXUIElementRef w){
 NSString *s=stringAX(w,kAXDocumentAttribute);
 NSURL *u=[NSURL URLWithString:s];
 if(u.isFileURL)return u.path;
 return s.isAbsolutePath?s:@"";
}

// titleAX 读取窗口标题，供没有文档路径的窗口在恢复时匹配
static NSString *titleAX(AXUIElementRef w){return stringAX(w,kAXTitleAttribute);}
// frameAX 从辅助功能属性读取窗口位置和尺寸，属性缺失时保留零值
static CGRect frameAX(AXUIElementRef w){
 CGPoint p=CGPointZero;
 CGSize z=CGSizeZero;
 id pos=readAX(w,kAXPositionAttribute), size=readAX(w,kAXSizeAttribute);
 if(pos&&size&&CFGetTypeID((__bridge CFTypeRef)pos)==AXValueGetTypeID()&&CFGetTypeID((__bridge CFTypeRef)size)==AXValueGetTypeID()){
  AXValueGetValue((__bridge AXValueRef)pos,kAXValueCGPointType,&p);
  AXValueGetValue((__bridge AXValueRef)size,kAXValueCGSizeType,&z);
 }
 return (CGRect){p,z};
}

// appWindows 限时查询指定应用的窗口，无法读取窗口列表时返回空数组
static NSArray *appWindows(NSRunningApplication *app){
 AXUIElementRef element=AXUIElementCreateApplication(app.processIdentifier);
 if(!element)return @[];
 AXUIElementSetMessagingTimeout(element,0.32);
 id list=readAX(element,kAXWindowsAttribute);
 CFRelease(element);
 return [list isKindOfClass:NSArray.class]?list:@[];
}


// df_access 查询当前进程的辅助功能授权状态，不主动发起授权
int df_access(void){return AXIsProcessTrusted();}
// df_running 按应用标识查找首个运行实例，未找到时返回 0
int df_running(const char *identifier){
 @autoreleasepool {
  NSString *ident=[NSString stringWithUTF8String:identifier];
  return [NSRunningApplication runningApplicationsWithBundleIdentifier:ident].firstObject.processIdentifier;
 }
}


// df_windows 按筛选范围采集标准窗口，缺少权限或无法采集窗口时保留应用级记录
char *df_windows(const char *bundles){
 @autoreleasepool {
 @try{
  NSArray *filter=[[NSString stringWithUTF8String:bundles] componentsSeparatedByString:@"\n"];
  NSMutableArray *rows=[NSMutableArray array];
  BOOL trusted=AXIsProcessTrusted();
  for(NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications){
   if(app.activationPolicy!=NSApplicationActivationPolicyRegular||!app.bundleURL.isFileURL||app.processIdentifier==getpid()||!app.bundleIdentifier)continue;
   if(bundles[0] && ![filter containsObject:app.bundleIdentifier])continue;
   NSString *identifier=app.bundleIdentifier;
   NSString *application=app.bundleURL.path;
   NSString *name=app.localizedName?:application.lastPathComponent;
   BOOL added=NO;
   BOOL browser=[identifier isEqualToString:@"com.google.Chrome"]||[identifier isEqualToString:@"com.apple.Safari"];
   // 浏览器标签由单独的自动化接口读取，通用采集只记录浏览器应用
   if(trusted && !browser){
    for(id obj in appWindows(app)){
     AXUIElementRef win=(__bridge AXUIElementRef)obj;
     AXUIElementSetMessagingTimeout(win,0.25);
     if(![stringAX(win,kAXSubroleAttribute) isEqualToString:@"AXStandardWindow"])continue;
     NSString *title=titleAX(win);
     if(!title.length)continue;
     CGRect f=frameAX(win);
     NSString *doc=fileAX(win);
     NSMutableDictionary *row=[@{@"Kind":@"window",@"Name":title,@"Bundle":identifier,@"Target":application,@"Anchor":title,
       @"Frame":@{@"X":@(round(f.origin.x)),@"Y":@(round(f.origin.y)),@"W":@(round(f.size.width)),@"H":@(round(f.size.height))}} mutableCopy];
     if(doc.length){
      row[@"Target"]=doc;
      row[@"Anchor"]=@"";
      if([identifier isEqualToString:@"com.mitchellh.ghostty"]||[identifier isEqualToString:@"com.apple.Terminal"])row[@"Kind"]=@"terminal";
      else row[@"Kind"]=[identifier isEqualToString:@"com.apple.finder"]?@"folder":@"file";
     }
     [rows addObject:row];added=YES;
    }
   }
   if(!added)[rows addObject:@{@"Kind":@"app",@"Name":name,@"Bundle":identifier,@"Target":application}];
  }
  NSData *data=[NSJSONSerialization dataWithJSONObject:rows options:0 error:nil];
  if(!data)return NULL;
  return strndup(data.bytes,data.length);
 }@catch(NSException *e){return NULL;}
 }
}


// reachable 选择与原窗口重叠面积最大的在线屏幕，均不重叠时回到主屏并限制窗口边界
static CGRect reachable(CGRect f){
 CGDirectDisplayID ids[32];uint32_t count=0;
 CGGetActiveDisplayList(32,ids,&count);
 CGRect screen=CGDisplayBounds(CGMainDisplayID());
 CGFloat best=0;
 for(uint32_t i=0;i<count;i++){
  CGRect b=CGDisplayBounds(ids[i]),overlap=CGRectIntersection(b,f);
  CGFloat area=CGRectIsNull(overlap)?0:overlap.size.width*overlap.size.height;
  if(area>best){screen=b;best=area;}
 }
 f.size.width=MIN(f.size.width,screen.size.width);
 f.size.height=MIN(f.size.height,screen.size.height-32);
 f.origin.x=MAX(screen.origin.x,MIN(f.origin.x,CGRectGetMaxX(screen)-f.size.width));
 f.origin.y=MAX(screen.origin.y+24,MIN(f.origin.y,CGRectGetMaxY(screen)-f.size.height));
 return f;
}


// df_arrange 按文档路径或标题匹配窗口，取消最小化、恢复布局并回读实际位置
int df_arrange(const char *identifier,const char *title,const char *document,int x,int y,int w,int h){
 @autoreleasepool {
 @try{
  if(!AXIsProcessTrusted())return -1;
  NSString *ident=[NSString stringWithUTF8String:identifier];
  NSString *label=[NSString stringWithUTF8String:title];
  NSString *doc=[NSString stringWithUTF8String:document];
  for(NSRunningApplication *app in [NSRunningApplication runningApplicationsWithBundleIdentifier:ident]){
   for(id obj in appWindows(app)){
    AXUIElementRef win=(__bridge AXUIElementRef)obj;
    AXUIElementSetMessagingTimeout(win,0.3);
    if(doc.length){
     if(![fileAX(win) isEqualToString:doc])continue;
    }else if(!label.length||![titleAX(win) isEqualToString:label])continue;
    [app unhide];
    if([readAX(win,kAXMinimizedAttribute) boolValue])AXUIElementSetAttributeValue(win,kAXMinimizedAttribute,kCFBooleanFalse);
    BOOL arranged=YES;
    if(w>0&&h>0){
     CGRect desired=reachable(CGRectMake(x,y,w,h));
     AXValueRef size=AXValueCreate(kAXValueCGSizeType,&desired.size);
     AXValueRef pos=AXValueCreate(kAXValueCGPointType,&desired.origin);
     AXUIElementSetAttributeValue(win,kAXPositionAttribute,pos);
     // 部分应用在调整尺寸时会移动窗口，设置尺寸后需再次写入目标位置
     AXUIElementSetAttributeValue(win,kAXSizeAttribute,size);
     AXUIElementSetAttributeValue(win,kAXPositionAttribute,pos);
     CFRelease(size);CFRelease(pos);
     CGRect actual=frameAX(win);
     arranged=(fabs(actual.origin.x-desired.origin.x)<=4 && fabs(actual.origin.y-desired.origin.y)<=4 &&
      fabs(actual.size.width-desired.size.width)<=4 && fabs(actual.size.height-desired.size.height)<=4);
    }
    AXUIElementPerformAction(win,kAXRaiseAction);
    return arranged?1:2;
   }
  }
  return 0;
 }@catch(NSException *e){return 0;}
 }
}
