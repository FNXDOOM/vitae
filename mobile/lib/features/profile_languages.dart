import 'package:flutter/material.dart';
import '../data/live_api.dart';

class ProfileLanguagesScreen extends StatefulWidget {
  const ProfileLanguagesScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.writable,
  });
  final LiveApi api;
  final Device device;
  final String profile;
  final bool writable;
  @override
  State<ProfileLanguagesScreen> createState() => _LanguagesState();
}

class _LanguagesState extends State<ProfileLanguagesScreen> {
  LanguageList? list;
  String? error;
  bool busy = false;

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    if (busy) return;
    setState(() {
      busy = true;
      error = null;
      list = null;
    });
    try {
      final result = await widget.api.languages(widget.device, widget.profile);
      if (mounted) setState(() => list = result);
    } catch (_) {
      if (mounted) {
        setState(
          () => error =
              'Could not load languages. Check the connection and refresh.',
        );
      }
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<void> edit({ProfileLanguage? item, bool remove = false}) async {
    final snapshot = list;
    if (snapshot == null || busy || !widget.writable) return;
    final form = GlobalKey<FormState>();
    var name = item?.name ?? '';
    var level = item?.level;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text(
          remove
              ? 'Remove $name?'
              : item == null
              ? 'Add a language'
              : 'Change level for $name',
        ),
        content: Form(
          key: form,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                remove
                    ? 'This removes the language from every profile.'
                    : item == null
                    ? 'This updates all profiles. If the language already exists, its level will change.'
                    : 'This changes the proficiency level across all profiles.',
              ),
              if (item == null)
                TextFormField(
                  autofocus: true,
                  decoration: const InputDecoration(labelText: 'Language'),
                  onChanged: (value) => name = value.trim(),
                  validator: (_) => name.isEmpty || name.length > 100
                      ? 'Use 1 to 100 characters.'
                      : null,
                ),
              if (!remove)
                DropdownButtonFormField<String>(
                  isExpanded: true,
                  initialValue: level,
                  decoration: const InputDecoration(labelText: 'Proficiency'),
                  items: [
                    for (final entry in languageLevels.entries)
                      DropdownMenuItem(
                        value: entry.key,
                        child: Text(
                          entry.value,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                  ],
                  onChanged: (value) => level = value,
                  validator: (value) =>
                      value == null ? 'Choose a level.' : null,
                ),
            ],
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () {
              if (form.currentState!.validate()) Navigator.pop(ctx, true);
            },
            child: Text(remove ? 'Remove from all' : 'Save for all'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        (!remove && item != null && level == item.level)) {
      return;
    }
    setState(() => busy = true);
    try {
      await widget.api.changeLanguage(
        widget.device,
        widget.profile,
        snapshot.revision,
        remove
            ? 'REMOVE'
            : item == null
            ? 'ADD'
            : 'LEVEL',
        id: item?.id,
        name: item == null ? name : null,
        level: remove ? null : level,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        list = null;
        error = e is LiveError && e.status == 409
            ? 'Languages changed elsewhere. Refresh before editing again.'
            : 'Save unconfirmed. Refresh to check the saved languages.';
      });
      return;
    }
    if (!mounted) return;
    busy = false;
    await load();
  }

  @override
  Widget build(BuildContext context) {
    final items = list?.items;
    return Scaffold(
      appBar: AppBar(
        title: const Text('Languages'),
        actions: [
          IconButton(
            tooltip: 'Refresh languages',
            onPressed: busy ? null : load,
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      body: SafeArea(
        child: Column(
          children: [
            if (busy) const LinearProgressIndicator(),
            Expanded(
              child: ListView.builder(
                itemCount: 1 + (items?.length ?? 0),
                itemBuilder: (context, index) {
                  if (index == 0) {
                    return Padding(
                      padding: const EdgeInsets.all(16),
                      child: Column(
                        children: [
                          const Text(
                            'Languages and proficiency levels are shared across all profiles.',
                          ),
                          if (error != null) ...[
                            Text(error!),
                            TextButton(
                              onPressed: load,
                              child: const Text('Reload languages'),
                            ),
                          ],
                          if (items != null && widget.writable)
                            TextButton.icon(
                              onPressed: busy ? null : () => edit(),
                              icon: const Icon(Icons.add),
                              label: const Text('Add language'),
                            ),
                          if (items != null && items.isEmpty)
                            const Text('No languages saved.'),
                        ],
                      ),
                    );
                  }
                  final item = items![index - 1];
                  return ListTile(
                    key: ValueKey(item.id),
                    title: Text(item.name),
                    subtitle: Text(languageLevels[item.level]!),
                    trailing: widget.writable
                        ? PopupMenuButton<String>(
                            enabled: !busy,
                            tooltip: 'Edit ${item.name}',
                            onSelected: (action) =>
                                edit(item: item, remove: action == 'remove'),
                            itemBuilder: (_) => const [
                              PopupMenuItem(
                                value: 'level',
                                child: Text('Change level'),
                              ),
                              PopupMenuItem(
                                value: 'remove',
                                child: Text('Remove language'),
                              ),
                            ],
                          )
                        : null,
                  );
                },
              ),
            ),
          ],
        ),
      ),
    );
  }
}
