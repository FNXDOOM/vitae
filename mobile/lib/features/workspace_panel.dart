import 'package:flutter/material.dart';

/// The live workspace scrolls the heading, recovery controls and panel
/// together. A panel shown on its own needs its own viewport.
class WorkspacePanel extends StatelessWidget {
  const WorkspacePanel({
    super.key,
    required this.padding,
    required this.children,
  });

  final EdgeInsets padding;
  final List<Widget> children;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (_, constraints) => constraints.hasBoundedHeight
        ? ListView(padding: padding, children: children)
        : Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: children,
          ),
  );
}
