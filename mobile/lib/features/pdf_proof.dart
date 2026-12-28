import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:printing/printing.dart';

/// Keep the original download separate from the lower-resolution screen images.
class PdfOutput {
  const PdfOutput();

  Stream<Uint8List> pages(Uint8List bytes) async* {
    await for (final page in Printing.raster(bytes, dpi: 110)) {
      if (page.width * page.height > 3000000) {
        throw const FormatException('Page too large.');
      }
      yield await page.toPng();
    }
  }

  Future<void> share(Uint8List bytes, String filename) async {
    await Printing.sharePdf(bytes: bytes, filename: filename);
  }
}

class PdfProof extends StatefulWidget {
  const PdfProof({
    super.key,
    required this.bytes,
    required this.title,
    required this.output,
    required this.current,
    required this.invalidated,
    required this.canvas,
    this.filename,
    this.shareOnPreviewFailure = false,
    this.remember,
  });

  final Uint8List bytes;
  final String title;
  final String? filename;
  final bool shareOnPreviewFailure;
  final PdfOutput output;
  final bool Function() current;
  final Future<void> invalidated;
  final Color canvas;
  final Future<void> Function()? remember;

  @override
  State<PdfProof> createState() => _PdfProofState();
}

class _PdfProofState extends State<PdfProof> {
  final pages = <MemoryImage>[];
  int index = 0;
  bool ready = false, sharing = false, stale = false;
  bool saving = false, remembered = false;
  String? problem;
  StreamSubscription<Uint8List>? subscription;
  Timer? deadline;

  @override
  void initState() {
    super.initState();
    widget.invalidated.then((_) {
      if (!mounted) return;
      release();
      setState(() => stale = true);
    });
    load();
  }

  void release() {
    deadline?.cancel();
    subscription?.cancel().ignore();
    subscription = null;
    for (final page in pages) {
      page.evict().ignore();
    }
    pages.clear();
  }

  void changePage(int next) {
    pages[index].evict().ignore();
    setState(() => index = next);
  }

  @override
  void dispose() {
    release();
    super.dispose();
  }

  void fail() {
    if (!mounted || stale) return;
    release();
    setState(() {
      // Base résumés have no separate share action outside this preview.
      ready = widget.shareOnPreviewFailure;
      problem = ready
          ? 'Could not preview this PDF. You can still share the original file.'
          : 'Could not preview this PDF. Close the preview to read the saved text or share the original file.';
    });
  }

  void load() {
    var total = 0;
    try {
      deadline = Timer(const Duration(seconds: 20), fail);
      subscription = widget.output
          .pages(widget.bytes)
          .listen(
            (png) {
              if (!mounted || stale || !widget.current()) return;
              total += png.length;
              if (pages.length >= 12 ||
                  total > 24 * 1024 * 1024 ||
                  png.isEmpty) {
                fail();
                return;
              }
              setState(() => pages.add(MemoryImage(png)));
            },
            onError: (Object _) => fail(),
            cancelOnError: true,
            onDone: () {
              deadline?.cancel();
              if (!mounted || stale) return;
              if (pages.isEmpty) return fail();
              setState(() => ready = true);
            },
          );
    } catch (_) {
      fail();
    }
  }

  Future<void> rememberStyle() async {
    if (saving || remembered || stale || !ready || !widget.current()) return;
    setState(() => saving = true);
    try {
      await widget.remember!();
      if (mounted) setState(() => remembered = true);
    } catch (_) {
      if (mounted && widget.current()) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text(
              'Could not remember this style. You can still share the PDF.',
            ),
          ),
        );
      }
    } finally {
      if (mounted) setState(() => saving = false);
    }
  }

  Future<void> share() async {
    if (sharing || !ready || stale || !widget.current()) return;
    setState(() {
      sharing = true;
      problem = null;
    });
    try {
      await widget.output.share(
        widget.bytes,
        widget.filename ?? '${widget.title}.pdf',
      );
    } catch (_) {
      if (mounted) setState(() => problem = 'Could not open the share sheet.');
    } finally {
      if (mounted) setState(() => sharing = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final unavailable = stale || !widget.current();
    return Dialog.fullscreen(
      child: Scaffold(
        backgroundColor: widget.canvas,
        appBar: AppBar(
          leading: const CloseButton(),
          title: Text(
            '${widget.title} preview',
            overflow: TextOverflow.ellipsis,
          ),
          actions: [
            IconButton(
              tooltip: 'Share PDF',
              onPressed: unavailable || !ready || sharing ? null : share,
              icon: const Icon(Icons.ios_share_outlined),
            ),
          ],
        ),
        body: SafeArea(
          child: unavailable
              ? const Center(
                  child: Text('Document changed. Reopen the preview.'),
                )
              : Column(
                  children: [
                    if (ready && widget.remember != null)
                      TextButton.icon(
                        onPressed: saving || remembered ? null : rememberStyle,
                        icon: Icon(
                          remembered ? Icons.check : Icons.bookmark_border,
                        ),
                        label: Text(
                          remembered
                              ? 'Style remembered'
                              : 'Remember on this device',
                        ),
                      ),
                    if (!ready && problem == null)
                      const LinearProgressIndicator(),
                    if (problem != null)
                      Padding(
                        padding: const EdgeInsets.all(20),
                        child: Text(problem!),
                      ),
                    if (pages.isNotEmpty) ...[
                      Expanded(
                        child: InteractiveViewer(
                          key: ValueKey(index),
                          minScale: 1,
                          maxScale: 5,
                          child: Padding(
                            padding: const EdgeInsets.all(12),
                            child: Center(
                              child: Image(
                                image: pages[index],
                                frameBuilder: (_, child, _, _) => ColoredBox(
                                  color: Colors.white,
                                  child: child,
                                ),
                                fit: BoxFit.contain,
                                semanticLabel:
                                    '${widget.title}, page ${index + 1}',
                                errorBuilder: (_, _, _) =>
                                    const Text('Page could not be displayed.'),
                              ),
                            ),
                          ),
                        ),
                      ),
                      Wrap(
                        crossAxisAlignment: WrapCrossAlignment.center,
                        children: [
                          IconButton(
                            tooltip: 'Previous page',
                            onPressed: index == 0
                                ? null
                                : () => changePage(index - 1),
                            icon: const Icon(Icons.chevron_left),
                          ),
                          Text(
                            ready
                                ? 'Page ${index + 1} of ${pages.length}'
                                : 'Page ${index + 1}',
                          ),
                          IconButton(
                            tooltip: 'Next page',
                            onPressed: index + 1 >= pages.length
                                ? null
                                : () => changePage(index + 1),
                            icon: const Icon(Icons.chevron_right),
                          ),
                        ],
                      ),
                    ],
                  ],
                ),
        ),
      ),
    );
  }
}
