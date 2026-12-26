#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import "window.h"

static id readAX(AXUIElementRef el, CFStringRef key){
 CFTypeRef value=NULL;
 if(AXUIElementCopyAttributeValue(el,key,&value)!=kAXErrorSuccess)return nil;
 return CFBridgingRelease(value);
}
static NSString *stringAX(AXUIElementRef w,CFStringRef key){
 id s=readAX(w,key);
 if([s isKindOfClass:[NSURL class]])return [s absoluteString];
 return [s isKindOfClass:[NSString class]]?s:@"";
}
static NSString *fileAX(AXUIElementRef w){
 NSString *s=stringAX(w,kAXDocumentAttribute);
 NSURL *u=[NSURL URLWithString:s];
 if(u.isFileURL)return u.path;
 return s.isAbsolutePath?s:@"";
}
static NSString *titleAX(AXUIElementRef w){return stringAX(w,kAXTitleAttribute);}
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
static NSArray *appWindows(NSRunningApplication *app){
 AXUIElementRef element=AXUIElementCreateApplication(app.processIdentifier);
 if(!element)return @[];
 AXUIElementSetMessagingTimeout(element,0.32);
 id list=readAX(element,kAXWindowsAttribute);
 CFRelease(element);
 return [list isKindOfClass:NSArray.class]?list:@[];
}

int df_access(void){return AXIsProcessTrusted();}
int df_running(const char *identifier){
 @autoreleasepool {
  NSString *ident=[NSString stringWithUTF8String:identifier];
  return [NSRunningApplication runningApplicationsWithBundleIdentifier:ident].firstObject.processIdentifier;
 }
}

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

// Keep the saved position on the original display, or move it to the
// main display if the monitor was disconnected.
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
