# Glossary

## Kernel

The library that plans bundle order, selects roles and runs the lifecycle hooks of a Concertalis application.

## Bundle

One unit of application wiring, identified by a stable ID and the IDs it requires.

## Bundle ID

The dotted lower-case identifier that names a bundle and is what another bundle's requirements point at.

## Requirement

A bundle ID that another bundle lists, which the plan must place earlier in the start order.

## Role

A named runtime role such as `http`, `worker`, `scheduler` or `console` that activates the bundles sharing it.

## Phase

One step of the application lifecycle, ordered from construct through ready to drain and stop.

## Plan

The deterministic total start order for a set of bundles, taking the lexically smallest ready bundle at each step.

## Cycle

A group of bundles whose requirements close on each other, so none of them can ever become ready.

## Drain

The phase that stops accepting new work while in-flight work finishes, before hooks are stopped.

## Problem

One named building failure, carrying a kind, the bundle it concerns and a detail sentence.

## HookError

A lifecycle hook failure carrying its phase, bundle and original wrapped error.

## Descriptor

An exported `bundle` node carrying the kind-prefixed bundle ID, schema version, source span, evidence, metadata and declarations for the intelligence graph.
