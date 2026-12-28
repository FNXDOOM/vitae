import 'dart:async';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

import '../data/live_api.dart';

class PdfArchiveDialog extends StatefulWidget {
  const PdfArchiveDialog({
    super.key,
    required this.profileName,
    required this.prepare,
    required this.current,
    required this.invalidated,
    this.save,
  });
  final String profileName;
  final Future<PdfArchive> Function(Future<void> cancel) prepare;
  final bool Function() current;
  final Future<void> invalidated;
  final Future<Uri?> Function(PdfArchive file)? save;

  @override
  State<PdfArchiveDialog> createState() => _PdfArchiveDialogState();
}

class _PdfArchiveDialogState extends State<PdfArchiveDialog> {
  PdfArchive? file;
  String? problem;
  bool busy = false, stale = false;
  final cancel = Completer<void>();
  Timer? expiry;

  @override
  void initState() {
    super.initState();
    widget.invalidated.then((_) {
      if (!mounted) return;
      stop();
      setState(() {
        stale = true;
        file = null;
      });
    });
  }

  void stop() {
    expiry?.cancel();
    if (!cancel.isCompleted) cancel.complete();
  }

  @override
  void dispose() {
    stop();
    super.dispose();
  }

  bool get current =>
      mounted && !stale && !cancel.isCompleted && widget.current();

  Future<void> run() async {
    if (!current || busy) return;
    setState(() {
      busy = true;
      problem = null;
    });
    final ready = file;
    try {
      if (ready == null) {
        final result = await widget.prepare(cancel.future);
        if (!current) return;
        file = result;
        expiry = Timer(const Duration(minutes: 5), () {
          if (current) {
            setState(() {
              file = null;
              problem = 'The ZIP expired. Prepare a new one.';
            });
          }
        });
      } else {
        final saved =
            await (widget.save?.call(ready) ??
                FilePicker.saveFile(
                  fileName: ready.filename,
                  bytes: ready.bytes,
                  mimeType: 'application/zip',
                ));
        // Web initiates a download without exposing a destination URI.
        if (mounted && current && (saved != null || kIsWeb)) {
          Navigator.pop(context);
        }
      }
    } on LiveError catch (e) {
      problem = e.message;
    } catch (_) {
      problem = ready == null
          ? 'Could not prepare a complete ZIP. Try again.'
          : 'Could not save the ZIP. Choose another location.';
    } finally {
      if (current) {
        setState(() {
          busy = false;
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final ready = file;
    final unavailable = stale || !widget.current();
    return AlertDialog(
      title: const Text('Export tailored PDFs'),
      scrollable: true,
      content: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (unavailable)
            const Text(
              'This profile is no longer available. Close and refresh.',
            )
          else ...[
            if (ready == null)
              Text(
                'Include résumés and cover letters for ${widget.profileName}. Archived applications and drafts awaiting review are excluded.',
              )
            else
              Text(
                '${ready.count} ${ready.count == 1 ? 'PDF' : 'PDFs'} in ${ready.filename}',
              ),
            if (busy) ...[
              const SizedBox(height: 16),
              LinearProgressIndicator(
                semanticsLabel: ready == null ? 'Preparing PDFs' : 'Saving ZIP',
              ),
            ],
            if (problem != null)
              Padding(
                padding: const EdgeInsets.only(top: 12),
                child: Text(problem!),
              ),
          ],
        ],
      ),
      actions: [
        TextButton(
          onPressed: () {
            stop();
            Navigator.pop(context);
          },
          child: Text(unavailable ? 'Close' : 'Cancel'),
        ),
        if (!unavailable)
          FilledButton(
            onPressed: busy ? null : run,
            child: Text(ready == null ? 'Prepare ZIP' : 'Save ZIP'),
          ),
      ],
    );
  }
}
