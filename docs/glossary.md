# Glossary

## Kernel

The library that plans bundle order and names the lifecycle phases of a Concertalis application.

## Bundle

One unit of application wiring, identified by a stable ID and the IDs it requires.

## Bundle ID

The dotted lower-case identifier that names a bundle and is what another bundle's requirements point at.

## Requirement

A bundle ID that another bundle lists, which the plan must place earlier in the start order.

## Phase

One step of the application lifecycle, ordered from construct through ready to drain and stop.

## Plan

The deterministic total start order for a set of bundles, taking the lexically smallest ready bundle at each step.

## Cycle

A group of bundles whose requirements close on each other, so none of them can ever become ready.

## Drain

The phase that stops accepting new work while in-flight work finishes, before hooks are stopped.

## Problem

One named planning failure, carrying a kind, the bundle it concerns and a detail sentence.
