//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import "_cgo_export.h"

// A single nonpersistent view per CLI invocation. Only the bundled document
// may load. The browser opens a fixed URL on an explicit user action.
@interface YHMSetup : NSObject <WKNavigationDelegate, WKScriptMessageHandler, NSWindowDelegate>
@property(nonatomic) uintptr_t handle;
@property(nonatomic, strong) NSWindow *window;
@property(nonatomic, strong) WKWebView *view;
@property(nonatomic, copy) NSString *email;
@property(nonatomic) BOOL busy, ready, finished, failed;
@end
static YHMSetup *current;

@implementation YHMSetup
- (void)webView:(WKWebView *)view decidePolicyForNavigationAction:(WKNavigationAction *)action
 decisionHandler:(void (^)(WKNavigationActionPolicy))decision {
    BOOL allowed = !self.ready && action.targetFrame.mainFrame &&
        [action.request.URL.absoluteString isEqualToString:@"about:blank"];
    decision(allowed ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}
- (void)webView:(WKWebView *)view didFinishNavigation:(WKNavigation *)navigation {
    self.ready = YES;
    [view callAsyncJavaScript:@"window.configure(email)" arguments:@{@"email":self.email}
        inFrame:nil inContentWorld:WKContentWorld.pageWorld completionHandler:^(id value, NSError *error) {
            if (error) [self fail];
        }];
}
- (void)fail {
    self.failed = YES;
    if (!self.busy) [self.window close];
}
- (void)webViewWebContentProcessDidTerminate:(WKWebView *)webView { [self fail]; }
- (void)webView:(WKWebView *)view didFailNavigation:(WKNavigation *)nav withError:(NSError *)error { [self fail]; }
- (void)webView:(WKWebView *)view didFailProvisionalNavigation:(WKNavigation *)nav withError:(NSError *)error { [self fail]; }
- (BOOL)windowShouldClose:(NSWindow *)sender { return !self.busy; }
- (void)windowWillClose:(NSNotification *)note { [NSApp stopModal]; }
- (void)result:(NSString *)status {
    self.busy = NO;
    self.finished = [status isEqualToString:@"success"];
    if (self.failed) { [self.window close]; return; }
    [self.view callAsyncJavaScript:@"window.showResult(code)" arguments:@{@"code":status}
        inFrame:nil inContentWorld:WKContentWorld.pageWorld completionHandler:^(id value, NSError *error) {
            if (error) [self fail];
        }];
}
- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)msg {
    if (!self.ready || self.busy || !msg.frameInfo.mainFrame || msg.webView != self.view ||
        ![msg.body isKindOfClass:NSDictionary.class]) return;
    NSDictionary *body = msg.body;
    id action = body[@"action"];
    if ([action isEqual:@"close"]) { [self.window close]; return; }
    if (self.finished) return;
    if ([action isEqual:@"yahoo"]) {
        NSURL *url = [NSURL URLWithString:@"https://login.yahoo.com/account/security"];
        if (![NSWorkspace.sharedWorkspace openURL:url]) [self result:@"browser"];
    } else if ([action isEqual:@"connect"]) {
        NSString *email = body[@"email"], *code = body[@"password"];
        if (![email isKindOfClass:NSString.class] || ![code isKindOfClass:NSString.class] ||
            email.length > 254 || code.length > 128 ||
            [email containsString:@"\0"] || [code containsString:@"\0"]) {
            [self result:@"password"]; return;
        }
        self.busy = YES;
        connectYahoo(self.handle, (char *)email.UTF8String, (char *)code.UTF8String);
    }
}
@end

void reportSetup(const char *result) {
    NSString *status = [NSString stringWithUTF8String:result];
    dispatch_async(dispatch_get_main_queue(), ^{ [current result:status]; });
}

int showSetup(uintptr_t handle, const char *html, const char *email) {
    @autoreleasepool {
        if (!NSThread.isMainThread || current) return 1;
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        NSMenu *menu = [[NSMenu alloc] init];
        NSMenuItem *app = [menu addItemWithTitle:@"yhmcli" action:nil keyEquivalent:@""];
        app.submenu = [[NSMenu alloc] initWithTitle:@"yhmcli"];
        [app.submenu addItemWithTitle:@"Close setup" action:@selector(performClose:) keyEquivalent:@"w"];
        NSMenuItem *edit = [menu addItemWithTitle:@"Edit" action:nil keyEquivalent:@""];
        edit.submenu = [[NSMenu alloc] initWithTitle:@"Edit"];
        [edit.submenu addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
        [edit.submenu addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
        [edit.submenu addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
        [edit.submenu addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
        NSApp.mainMenu = menu;
        [NSApp finishLaunching];
        YHMSetup *ui = current = [[YHMSetup alloc] init];
        ui.handle = handle;
        ui.email = [NSString stringWithUTF8String:email];
        NSRect frame = NSMakeRect(0, 0, 760, 660);
        ui.window = [[NSWindow alloc] initWithContentRect:frame
            styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable
            backing:NSBackingStoreBuffered defer:NO];
        ui.window.releasedWhenClosed = NO;
        ui.window.delegate = ui;
        ui.window.title = @"yhmcli  ·  Yahoo Mail";
        ui.window.contentMinSize = NSMakeSize(600,500);
        ui.window.sharingType = NSWindowSharingNone;
        WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
        config.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
        [config.userContentController addScriptMessageHandler:ui name:@"setup"];
        ui.view = [[WKWebView alloc] initWithFrame:frame configuration:config];
        ui.view.navigationDelegate = ui;
        ui.window.contentView = ui.view;
        [ui.window center];
        [ui.view loadHTMLString:[NSString stringWithUTF8String:html] baseURL:nil];
        [ui.window makeKeyAndOrderFront:nil];
        [NSApp activate];
        [NSApp runModalForWindow:ui.window];
        [config.userContentController removeScriptMessageHandlerForName:@"setup"];
        current = nil;
        return ui.failed && !ui.finished;
    }
}
