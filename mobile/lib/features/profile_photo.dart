import 'dart:convert';
import 'dart:math' as math;
import 'dart:ui' as ui;
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:image/image.dart' as img;
import 'package:image_picker/image_picker.dart';
import '../data/live_api.dart';

Future<ui.Image> decodePortrait(Uint8List bytes) async {
  if (bytes.length > 12 * 1024 * 1024) throw const FormatException();
  final buffer = await ui.ImmutableBuffer.fromUint8List(bytes);
  try {
    final info = await ui.ImageDescriptor.encoded(buffer);
    try {
      if (info.width * info.height > 24000000) throw const FormatException();
      final scale = math.min(1.0, 2400 / math.max(info.width, info.height));
      final codec = await info.instantiateCodec(
        targetWidth: math.max(1, (info.width * scale).round()),
        targetHeight: math.max(1, (info.height * scale).round()),
      );
      try {
        return (await codec.getNextFrame()).image;
      } finally {
        codec.dispose();
      }
    } finally {
      info.dispose();
    }
  } finally {
    buffer.dispose();
  }
}

// The preview and the exported portrait use the same source rectangle.
class PortraitCrop extends CustomPainter {
  const PortraitCrop(this.image, this.zoom, this.x, this.y);
  final ui.Image image;
  final double zoom, x, y;
  @override
  void paint(Canvas canvas, Size size) {
    final w = math.min(image.width.toDouble(), image.height * .75) / zoom;
    final h = w * 4 / 3;
    final src = Rect.fromLTWH(
      (image.width - w) * x,
      (image.height - h) * y,
      w,
      h,
    );
    canvas.drawColor(Colors.white, BlendMode.src);
    canvas.drawImageRect(
      image,
      src,
      Offset.zero & size,
      Paint()..filterQuality = FilterQuality.high,
    );
  }

  @override
  bool shouldRepaint(PortraitCrop old) =>
      old.image != image || old.zoom != zoom || old.x != x || old.y != y;

  Future<String> export() async {
    final recorder = ui.PictureRecorder();
    paint(Canvas(recorder), const Size(720, 960));
    final picture = recorder.endRecording();
    try {
      final rendered = await picture.toImage(720, 960);
      try {
        final pixels = await rendered.toByteData(
          format: ui.ImageByteFormat.rawRgba,
        );
        if (pixels == null) throw const FormatException();
        return compute(
          encodePortrait,
          pixels.buffer.asUint8List(pixels.offsetInBytes, pixels.lengthInBytes),
        );
      } finally {
        rendered.dispose();
      }
    } finally {
      picture.dispose();
    }
  }
}

String encodePortrait(Uint8List pixels) {
  final image = img.Image.fromBytes(
    width: 720,
    height: 960,
    bytes: pixels.buffer,
    bytesOffset: pixels.offsetInBytes,
    numChannels: 4,
  );
  for (final quality in [90, 80, 65, 48, 32]) {
    final jpeg = img.encodeJpg(image, quality: quality);
    final src = 'data:image/jpeg;base64,${base64Encode(jpeg)}';
    if (src.length <= 700000) return src;
  }
  throw const FormatException();
}

class ProfilePhotoScreen extends StatefulWidget {
  const ProfilePhotoScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.writable,
    this.canRestore = false,
    this.pick,
  });
  final LiveApi api;
  final Device device;
  final String profile;
  final bool writable;
  final bool canRestore;
  final Future<Uint8List?> Function()? pick;
  @override
  State<ProfilePhotoScreen> createState() => _PhotoState();
}

class _PhotoState extends State<ProfilePhotoScreen> {
  ResumePhoto? saved;
  ({ResumePhoto photo, String key})? undo;
  ui.Image? original, selection;
  bool busy = false, removed = false, show = true, blocked = false;
  double zoom = 1, x = .5, y = .5;
  String? message;
  @override
  void initState() {
    super.initState();
    load();
  }

  @override
  void dispose() {
    original?.dispose();
    selection?.dispose();
    super.dispose();
  }

  Future<void> load() async {
    setState(() {
      busy = true;
      message = null;
    });
    try {
      final photo = await widget.api.photo(widget.device, widget.profile);
      ui.Image? image;
      if (photo.src.isNotEmpty) {
        try {
          image = await decodePortrait(base64Decode(photo.src.split(',').last));
        } catch (_) {
          message = 'This saved photo cannot be previewed.';
        }
      }
      if (!mounted) {
        image?.dispose();
        return;
      }
      original?.dispose();
      original = image;
      selection?.dispose();
      selection = null;
      saved = photo;
      if (photo.src.isNotEmpty) undo = null;
      show = photo.onResumes;
      removed = blocked = false;
    } catch (_) {
      blocked = true;
      message = 'Could not load the resume photo.';
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<Uint8List?> choose() async {
    final file = await ImagePicker().pickImage(
      source: ImageSource.gallery,
      maxWidth: 2400,
      maxHeight: 2400,
      requestFullMetadata: false,
    );
    if (file == null) return null;
    if (await file.length() > 12 * 1024 * 1024) throw const FormatException();
    return file.readAsBytes();
  }

  Future<void> pick() async {
    setState(() {
      busy = true;
      message = null;
    });
    try {
      final bytes = await (widget.pick ?? choose)();
      if (bytes == null || !mounted) return;
      final image = await decodePortrait(bytes);
      if (!mounted) {
        image.dispose();
        return;
      }
      selection?.dispose();
      selection = image;
      removed = false;
      zoom = 1;
      x = y = .5;
    } catch (_) {
      message = 'Choose a readable image up to 12 MB and 24 megapixels.';
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<void> save({bool restore = false}) async {
    if (busy || blocked || !widget.writable || restore && undo == null) return;
    final action = restore
        ? 'RESTORE'
        : removed
        ? 'REMOVE'
        : selection != null
        ? 'SAVE'
        : 'VISIBILITY';
    final ok = await showDialog<bool>(
      context: context,
      builder: (c) => AlertDialog(
        title: Text(
          restore
              ? 'Restore photo for all profiles?'
              : removed
              ? 'Remove photo from all profiles?'
              : 'Update photo for all profiles?',
        ),
        content: const Text(
          'This can change future exports of saved resumes, including sent applications. Previously sent files stay unchanged.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(c, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(c, true),
            child: const Text('Confirm'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    setState(() {
      busy = true;
      message = null;
    });
    var submitted = false;
    try {
      final src = action == 'SAVE'
          ? await PortraitCrop(selection!, zoom, x, y).export()
          : null;
      if (!mounted) return;
      submitted = true;
      final key = draftKey();
      await widget.api.savePhoto(
        widget.device,
        widget.profile,
        saved!.revision,
        action,
        key: key,
        src: restore ? undo!.photo.src : src,
        removalKey: restore ? undo!.key : null,
        onResumes: restore
            ? undo!.photo.onResumes
            : removed
            ? null
            : show,
      );
      if (mounted && action == 'REMOVE' && widget.canRestore) {
        undo = (photo: saved!, key: key);
        await load();
        return;
      }
      if (mounted) Navigator.pop(context);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        blocked = submitted;
        message = !submitted
            ? 'Could not prepare this photo. Try another image.'
            : e is LiveError && e.status == 409
            ? 'Photo changed elsewhere. Reload before editing.'
            : 'Save unconfirmed. Reload to check the saved photo.';
      });
    }
  }

  Widget slider(
    String label,
    double value,
    double min,
    double max,
    ValueChanged<double> change,
  ) => Column(
    children: [
      Text(label),
      Slider(
        value: value,
        min: min,
        max: max,
        onChanged: busy ? null : (v) => setState(() => change(v)),
      ),
    ],
  );

  @override
  Widget build(BuildContext context) {
    final photo = saved;
    final image = selection ?? original;
    final existing = photo != null && photo.src.isNotEmpty;
    final changed =
        removed ||
        selection != null ||
        photo != null && show != photo.onResumes;
    return PopScope<void>(
      canPop: !busy || photo == null,
      child: Scaffold(
        appBar: AppBar(
          title: const Text('Resume photo'),
          actions: [
            if (widget.writable && photo != null)
              TextButton(
                onPressed: busy || blocked || !changed ? null : save,
                child: const Text('Save'),
              ),
          ],
        ),
        body: SafeArea(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(20),
            child: Column(
              children: [
                if (busy) const LinearProgressIndicator(),
                const Text(
                  'Shared across all profiles. New photos are cropped before upload.',
                ),
                if (message != null) Text(message!),
                if (blocked)
                  TextButton(
                    onPressed: busy ? null : load,
                    child: const Text('Reload photo'),
                  )
                else if (photo != null) ...[
                  const SizedBox(height: 16),
                  if (image != null && !removed)
                    Semantics(
                      image: true,
                      label: 'Resume photo preview',
                      child: ConstrainedBox(
                        constraints: const BoxConstraints(maxWidth: 216),
                        child: AspectRatio(
                          aspectRatio: .75,
                          child: ClipRect(
                            child: CustomPaint(
                              painter: PortraitCrop(image, zoom, x, y),
                            ),
                          ),
                        ),
                      ),
                    )
                  else if (removed || !existing)
                    Text(
                      removed
                          ? 'Photo will be removed when you save.'
                          : 'No photo saved.',
                    ),
                  if (selection != null && !removed) ...[
                    slider('Zoom', zoom, 1, 4, (v) => zoom = v),
                    if (image!.width * 4 > image.height * 3 || zoom > 1)
                      slider('Horizontal position', x, 0, 1, (v) => x = v),
                    if (image.width * 4 < image.height * 3 || zoom > 1)
                      slider('Vertical position', y, 0, 1, (v) => y = v),
                  ],
                  if (!removed && (existing || selection != null))
                    SwitchListTile(
                      title: const Text('Show on resumes'),
                      value: show,
                      onChanged: !widget.writable || busy
                          ? null
                          : (v) => setState(() => show = v),
                    ),
                  if (widget.writable) ...[
                    if (undo != null && !existing && selection == null)
                      TextButton(
                        onPressed: busy ? null : () => save(restore: true),
                        child: const Text('Undo photo removal'),
                      ),
                    if (!removed)
                      FilledButton(
                        onPressed: busy ? null : pick,
                        child: Text(
                          existing || selection != null
                              ? 'Choose another photo'
                              : 'Choose photo',
                        ),
                      ),
                    if (existing && !removed)
                      TextButton(
                        onPressed: busy
                            ? null
                            : () => setState(() => removed = true),
                        child: const Text('Remove photo'),
                      ),
                    if (changed)
                      TextButton(
                        onPressed: busy
                            ? null
                            : () => setState(() {
                                selection?.dispose();
                                selection = null;
                                removed = false;
                                show = photo.onResumes;
                                zoom = 1;
                                x = y = .5;
                              }),
                        child: const Text('Undo changes'),
                      ),
                  ],
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}
