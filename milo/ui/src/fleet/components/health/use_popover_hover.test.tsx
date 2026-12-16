// Copyright 2026 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

import { act, renderHook } from '@testing-library/react';

import { usePopoverHover } from './use_popover_hover';

describe('usePopoverHover', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
    document.body.innerHTML = '';
  });

  it('ignores handleTogglePin when enablePinning is false', () => {
    const onClose = jest.fn();
    const trigger = document.createElement('button');
    document.body.appendChild(trigger);

    const { result } = renderHook(() =>
      usePopoverHover({ enablePinning: false, onClose }),
    );

    act(() => {
      result.current.handleTogglePin(trigger);
    });

    expect(result.current.open).toBe(false);
    expect(result.current.pinned).toBe(false);
    expect(result.current.anchorEl).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('pins and unpins on handleTogglePin and ignores hover close while pinned', () => {
    const onClose = jest.fn();
    const trigger = document.createElement('button');
    document.body.appendChild(trigger);

    const { result } = renderHook(() =>
      usePopoverHover({ enablePinning: true, leaveDelay: 100, onClose }),
    );

    act(() => {
      result.current.handleTogglePin(trigger);
    });
    expect(result.current.open).toBe(true);
    expect(result.current.pinned).toBe(true);

    // Hover leave should not close a pinned popover.
    act(() => {
      result.current.handleClose();
      jest.advanceTimersByTime(500);
    });
    expect(result.current.open).toBe(true);
    expect(result.current.pinned).toBe(true);
    expect(onClose).not.toHaveBeenCalled();

    // Toggling the same trigger unpins and closes.
    act(() => {
      result.current.handleTogglePin(trigger);
    });
    expect(result.current.open).toBe(false);
    expect(result.current.pinned).toBe(false);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('dismisses pinned popover on Escape and restores focus to trigger', () => {
    const onClose = jest.fn();
    const trigger = document.createElement('button');
    const other = document.createElement('button');
    document.body.append(trigger, other);
    other.focus();

    const { result } = renderHook(() =>
      usePopoverHover({ enablePinning: true, onClose }),
    );

    act(() => {
      result.current.handleTogglePin(trigger);
    });
    expect(result.current.open).toBe(true);

    act(() => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    });

    expect(result.current.open).toBe(false);
    expect(result.current.pinned).toBe(false);
    expect(document.activeElement).toBe(trigger);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('keeps pinned popover open on mousedown/wheel over SVG elements inside .MuiPopper-root and closes on outside click', () => {
    const onClose = jest.fn();
    const trigger = document.createElement('button');
    const popper = document.createElement('div');
    popper.className = 'MuiPopper-root';
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    svg.appendChild(path);
    popper.appendChild(svg);
    const outside = document.createElement('div');
    document.body.append(trigger, popper, outside);

    const { result } = renderHook(() =>
      usePopoverHover({ enablePinning: true, onClose }),
    );

    act(() => {
      result.current.handleTogglePin(trigger);
    });
    expect(result.current.open).toBe(true);

    // Clicking or scrolling on an SVGElement inside the popper must not close it.
    act(() => {
      path.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
      path.dispatchEvent(new Event('wheel', { bubbles: true }));
    });
    expect(result.current.open).toBe(true);
    expect(result.current.pinned).toBe(true);
    expect(onClose).not.toHaveBeenCalled();

    // Clicking the trigger itself is handled by the trigger's own click handler, not outside-click.
    act(() => {
      trigger.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
    });
    expect(result.current.open).toBe(true);

    // Clicking outside closes the pinned popover.
    act(() => {
      outside.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
    });
    expect(result.current.open).toBe(false);
    expect(result.current.pinned).toBe(false);
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
