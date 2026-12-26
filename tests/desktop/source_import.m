// Included inside OpenSurgeWebViewGuard only in a temporary test build.
- (void)webView:(WKWebView *)view runOpenPanelWithParameters:(WKOpenPanelParameters *)parameters
  initiatedByFrame:(WKFrameInfo *)frame completionHandler:(void (^)(NSArray<NSURL *> *))reply {
    NSString *dir = NSProcessInfo.processInfo.environment[@"OPENSURGE_IMPORT_TEST"];
    NSData *data = [NSData dataWithContentsOfFile:[dir stringByAppendingPathComponent:@"files.json"]];
    NSArray *files = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    static NSUInteger next = 0;
    if (!frame.isMainFrame || !isInternal(frame.request.URL) || next >= files.count) { reply(nil); return; }
    NSString *file = files[next++];
    NSLog(@"Import test: %@", file);
    reply(@[[NSURL fileURLWithPath:[dir stringByAppendingPathComponent:file]]]);
}

- (void)startImportTest {
    NSString *dir = NSProcessInfo.processInfo.environment[@"OPENSURGE_IMPORT_TEST"];
    NSData *data = [NSData dataWithContentsOfFile:[dir stringByAppendingPathComponent:@"files.json"]];
    NSArray *files = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    NSString *script = [NSString stringWithFormat:
        @"(() => {const input = document.querySelector('.source-dropzone input');"
        "if (!input || input.disabled) return false;"
        "const count = document.querySelectorAll('.source-card').length;"
        "if (count === %lu) return true;"
        "if (window.started === count) return document.querySelector('.operation-notification.error')?.innerText ?? false;"
        "window.started = count;"
        "if (count %% 2 === 0) { input.click(); return false; }"
        "const picker = document.createElement('input'); picker.type = 'file';"
        "picker.onchange = () => { const dataTransfer = new DataTransfer();"
        "dataTransfer.items.add(picker.files[0]);"
        "input.closest('label').dispatchEvent(new DragEvent('drop', {dataTransfer, bubbles:true, cancelable:true}));"
        "picker.remove(); }; document.body.append(picker); picker.click(); return false; })()",
        (unsigned long)files.count];
    [NSTimer scheduledTimerWithTimeInterval:0.4 repeats:YES block:^(NSTimer *timer) {
        if (![self.webView.URL.path isEqualToString:@"/sources"]) return;
        [self.webView evaluateJavaScript:script completionHandler:^(id done, NSError *error) {
            if ([done isKindOfClass:NSString.class]) { NSLog(@"Import feedback: %@", done); }
            if (error) NSLog(@"Import test: %@", error);
            if ([done isEqual:@YES]) {
                [timer invalidate];
                [NSData.data writeToFile:[dir stringByAppendingPathComponent:@"complete"] atomically:YES];
            }
        }];
    }];
}
