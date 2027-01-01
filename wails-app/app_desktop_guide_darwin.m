//go:build darwin

// The floating card: the helper's icon, draggable into a System Settings
// permission list, placed by the System Settings window and following it.
#import <Cocoa/Cocoa.h>
#import <QuartzCore/QuartzCore.h>

static const CGFloat kWidth = 440, kHeight = 176;

@interface MonoGuideTile : NSView <NSDraggingSource>
@property(copy) NSString *path;
@property(strong) NSImageView *icon;
@property(strong) NSTextField *name, *chip;
@end

@implementation MonoGuideTile
- (instancetype)initWithFrame:(NSRect)frame {
  self = [super initWithFrame:frame];
  self.wantsLayer = YES;
  self.layer.cornerRadius = 12;
  self.layer.borderWidth = 1;
  _icon = [[NSImageView alloc] initWithFrame:NSMakeRect(12, 8, 44, 44)];
  _icon.imageScaling = NSImageScaleProportionallyUpOrDown;
  [_icon unregisterDraggedTypes];
  _name = [NSTextField labelWithString:@""];
  _name.frame = NSMakeRect(66, 30, frame.size.width - 76, 18);
  _name.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
  _name.lineBreakMode = NSLineBreakByTruncatingTail;
  _chip = [NSTextField labelWithString:@""];
  _chip.frame = NSMakeRect(66, 11, frame.size.width - 76, 16);
  _chip.font = [NSFont systemFontOfSize:11.5];
  _chip.textColor = NSColor.secondaryLabelColor;
  [self addSubview:_icon];
  [self addSubview:_name];
  [self addSubview:_chip];
  return self;
}
- (void)updateLayer {
  self.layer.backgroundColor = [NSColor.systemBlueColor colorWithAlphaComponent:0.14].CGColor;
  self.layer.borderColor = [NSColor.systemBlueColor colorWithAlphaComponent:0.7].CGColor;
}
- (BOOL)wantsUpdateLayer { return YES; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (BOOL)mouseDownCanMoveWindow { return NO; }
- (NSView *)hitTest:(NSPoint)point { return [super hitTest:point] ? self : nil; }
- (void)resetCursorRects { [self addCursorRect:self.bounds cursor:NSCursor.openHandCursor]; }
- (void)mouseDown:(NSEvent *)event {}
- (void)mouseDragged:(NSEvent *)event {
  NSURL *url = [NSURL fileURLWithPath:self.path isDirectory:YES];
  NSDraggingItem *item = [[NSDraggingItem alloc] initWithPasteboardWriter:url];
  [item setDraggingFrame:self.icon.frame contents:self.icon.image];
  [self beginDraggingSessionWithItems:@[ item ] event:event source:self];
}
- (NSDragOperation)draggingSession:(NSDraggingSession *)session
    sourceOperationMaskForDraggingContext:(NSDraggingContext)context {
  return NSDragOperationCopy | NSDragOperationLink | NSDragOperationGeneric;
}
@end

@interface MonoGuide : NSObject <NSWindowDelegate>
@property(strong) NSPanel *panel;
@property(strong) MonoGuideTile *tile;
@property(strong) NSTextField *body, *arrow;
@property(strong) NSTimer *timer;
@end

@implementation MonoGuide
- (instancetype)init {
  self = [super init];
  _panel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, kWidth, kHeight)
                                      styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                                                NSWindowStyleMaskUtilityWindow | NSWindowStyleMaskNonactivatingPanel
                                        backing:NSBackingStoreBuffered
                                          defer:NO];
  _panel.level = NSFloatingWindowLevel;
  _panel.hidesOnDeactivate = NO;
  _panel.releasedWhenClosed = NO;
  _panel.delegate = self;
  _panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
  NSView *view = _panel.contentView;
  _arrow = [NSTextField labelWithString:@"⬆"];
  _arrow.frame = NSMakeRect(18, 126, 30, 32);
  _arrow.font = [NSFont systemFontOfSize:24 weight:NSFontWeightBold];
  _arrow.textColor = NSColor.systemBlueColor;
  _arrow.wantsLayer = YES;
  _body = [NSTextField wrappingLabelWithString:@""];
  _body.frame = NSMakeRect(56, 84, kWidth - 74, 78);
  _body.font = [NSFont systemFontOfSize:12.5];
  _tile = [[MonoGuideTile alloc] initWithFrame:NSMakeRect(18, 14, kWidth - 36, 60)];
  [view addSubview:_arrow];
  [view addSubview:_body];
  [view addSubview:_tile];
  return self;
}

- (void)showApp:(NSString *)path title:(NSString *)title body:(NSString *)body chip:(NSString *)chip {
  self.panel.title = title;
  self.body.stringValue = body;
  self.tile.path = path;
  self.tile.icon.image = [NSWorkspace.sharedWorkspace iconForFile:path];
  self.tile.name.stringValue = path.lastPathComponent.stringByDeletingPathExtension;
  self.tile.chip.stringValue = chip;
  [self.arrow.layer removeAllAnimations];
  if (!NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) {
    CABasicAnimation *bounce = [CABasicAnimation animationWithKeyPath:@"transform.translation.y"];
    bounce.fromValue = @(-3);
    bounce.toValue = @(6);
    bounce.duration = 0.55;
    bounce.autoreverses = YES;
    bounce.repeatCount = HUGE_VALF;
    [self.arrow.layer addAnimation:bounce forKey:@"bounce"];
  }
  [self.timer invalidate];
  __weak MonoGuide *weak = self;
  self.timer = [NSTimer scheduledTimerWithTimeInterval:0.4 repeats:YES block:^(NSTimer *t) { [weak follow]; }];
  [self follow];
  [self.panel orderFrontRegardless];
}

// The frame of System Settings' window, or NSZeroRect. Window bounds and owner
// need no permission.
- (NSRect)settingsFrame {
  NSRunningApplication *app =
      [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.systempreferences"].firstObject;
  if (!app) return NSZeroRect;
  NSArray *windows = CFBridgingRelease(CGWindowListCopyWindowInfo(
      kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
  for (NSDictionary *w in windows) {
    if ([w[(id)kCGWindowOwnerPID] intValue] != app.processIdentifier || [w[(id)kCGWindowLayer] intValue] != 0) continue;
    CGRect r;
    if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)w[(id)kCGWindowBounds], &r)) continue;
    if (r.size.height < 300) continue;
    // Quartz counts from the top of the first screen, Cocoa from its bottom.
    CGFloat top = NSMaxY(NSScreen.screens.firstObject.frame);
    return NSMakeRect(r.origin.x, top - r.origin.y - r.size.height, r.size.width, r.size.height);
  }
  return NSZeroRect;
}

- (void)follow {
  NSRect settings = [self settingsFrame];
  NSRect screen = (NSScreen.mainScreen ?: NSScreen.screens.firstObject).visibleFrame;
  NSSize size = self.panel.frame.size;
  NSPoint p = NSMakePoint(NSMidX(screen) - size.width / 2, NSMinY(screen) + 24);
  if (!NSIsEmptyRect(settings)) {
    p.x = NSMidX(settings) - size.width / 2;
    p.y = NSMinY(settings) - size.height - 8;
    // No room below: lie over the bottom of the window, under its list.
    if (p.y < NSMinY(screen)) p.y = NSMinY(settings) + 12;
  }
  if (!NSEqualPoints(p, self.panel.frame.origin)) [self.panel setFrameOrigin:p];
}

- (void)close {
  [self.timer invalidate];
  self.timer = nil;
  [self.panel orderOut:nil];
}
- (void)windowWillClose:(NSNotification *)note { [self close]; }
@end

static MonoGuide *guide;

void monoGuideShow(const char *app, const char *title, const char *body, const char *chip) {
  NSString *a = @(app), *t = @(title), *b = @(body), *c = @(chip);
  dispatch_async(dispatch_get_main_queue(), ^{
    if (!guide) guide = [MonoGuide new];
    [guide showApp:a title:t body:b chip:c];
  });
}

void monoGuideClose(void) {
  dispatch_async(dispatch_get_main_queue(), ^{ [guide close]; });
}
