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

import { useCallback, useEffect, useRef, useState } from 'react';

export interface VirtualElement {
  getBoundingClientRect: () => DOMRect;
  contextElement?: Element;
}

export interface UsePopoverHoverOptions {
  readonly enabled?: boolean;
  readonly enterDelay?: number;
  readonly leaveDelay?: number;
  /**
   * When true, supports click/keyboard pinning (`handleTogglePin`) that keeps
   * the popover open on mouseleave until dismissed via Escape, clicking
   * outside, or toggling the trigger again.
   */
  readonly enablePinning?: boolean;
  readonly onClose?: () => void;
}

export interface UsePopoverHoverResult {
  readonly anchorEl: HTMLElement | VirtualElement | null;
  readonly open: boolean;
  readonly pinned: boolean;
  readonly handleOpen: (
    target: HTMLElement,
    clientX?: number,
    delay?: number,
  ) => void;
  readonly handleTogglePin: (target: HTMLElement, clientX?: number) => void;
  readonly handleClose: () => void;
  readonly cancelClose: () => void;
  readonly handleCloseImmediately: () => void;
}

const buildAnchor = (
  target: HTMLElement,
  clientX?: number,
): HTMLElement | VirtualElement => {
  if (typeof clientX === 'number' && clientX > 0) {
    const barRect = target.getBoundingClientRect();
    return {
      getBoundingClientRect: () =>
        new DOMRect(clientX, barRect.top, 0, barRect.height),
      contextElement: target,
    };
  }
  return target;
};

/**
 * Reusable hook managing hover intent delays, optional click/keyboard pinning,
 * locked initial cursor positioning, and automatic dismissal on window
 * scroll/wheel, Escape, or outside click.
 */
export const usePopoverHover = ({
  enabled = true,
  enterDelay = 120,
  leaveDelay = 200,
  enablePinning = false,
  onClose,
}: UsePopoverHoverOptions = {}): UsePopoverHoverResult => {
  const [anchorEl, setAnchorEl] = useState<HTMLElement | VirtualElement | null>(
    null,
  );
  const [pinned, setPinned] = useState(false);
  const pinnedRef = useRef(false);
  const triggerElRef = useRef<HTMLElement | null>(null);
  const openTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const closeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const clearTimers = useCallback(() => {
    if (openTimerRef.current) {
      clearTimeout(openTimerRef.current);
      openTimerRef.current = null;
    }
    if (closeTimerRef.current) {
      clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }, []);

  const handleCloseImmediately = useCallback(() => {
    clearTimers();
    pinnedRef.current = false;
    triggerElRef.current = null;
    setPinned(false);
    setAnchorEl(null);
    onCloseRef.current?.();
  }, [clearTimers]);

  const cancelClose = useCallback(() => {
    if (closeTimerRef.current) {
      clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }, []);

  const handleOpen = useCallback(
    (target: HTMLElement, clientX?: number, delay = enterDelay) => {
      if (enablePinning && pinnedRef.current) return;
      cancelClose();
      if (openTimerRef.current) {
        clearTimeout(openTimerRef.current);
        openTimerRef.current = null;
      }

      if (!enabled) return;

      const applyAnchor = () => {
        triggerElRef.current = target;
        setAnchorEl(buildAnchor(target, clientX));
      };

      if (delay > 0) {
        openTimerRef.current = setTimeout(applyAnchor, delay);
      } else {
        applyAnchor();
      }
    },
    [cancelClose, enabled, enablePinning, enterDelay],
  );

  const handleTogglePin = useCallback(
    (target: HTMLElement, clientX?: number) => {
      if (!enabled || !enablePinning) return;
      clearTimers();
      if (pinnedRef.current && triggerElRef.current === target) {
        pinnedRef.current = false;
        triggerElRef.current = null;
        setPinned(false);
        setAnchorEl(null);
        onCloseRef.current?.();
        return;
      }
      pinnedRef.current = true;
      triggerElRef.current = target;
      setPinned(true);
      setAnchorEl(buildAnchor(target, clientX));
    },
    [clearTimers, enabled, enablePinning],
  );

  const handleClose = useCallback(() => {
    if (enablePinning && pinnedRef.current) return;
    if (openTimerRef.current) {
      clearTimeout(openTimerRef.current);
      openTimerRef.current = null;
    }
    if (closeTimerRef.current) {
      clearTimeout(closeTimerRef.current);
    }
    closeTimerRef.current = setTimeout(() => {
      triggerElRef.current = null;
      setAnchorEl(null);
      onCloseRef.current?.();
    }, leaveDelay);
  }, [enablePinning, leaveDelay]);

  // Clean up timers on unmount
  useEffect(() => clearTimers, [clearTimers]);

  const open = Boolean(anchorEl && enabled);

  // Close hover popovers on scroll/wheel (unless scrolling inside the popper),
  // and close pinned popovers on Escape or outside pointerdown.
  useEffect(() => {
    if (!open) return;

    const handleScrollOrWheel = (e: Event) => {
      const target = e.target;
      if (target instanceof Element && target.closest('.MuiPopper-root')) {
        return;
      }
      handleCloseImmediately();
    };

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        const triggerToRestore = pinnedRef.current
          ? triggerElRef.current
          : null;
        handleCloseImmediately();
        triggerToRestore?.focus();
      }
    };

    const handlePointerDown = (e: MouseEvent) => {
      if (!pinnedRef.current) return;
      const target = e.target;
      if (
        target instanceof Node &&
        (triggerElRef.current?.contains(target) ||
          (target instanceof Element && target.closest('.MuiPopper-root')))
      ) {
        return;
      }
      handleCloseImmediately();
    };

    window.addEventListener('wheel', handleScrollOrWheel, {
      capture: true,
      passive: true,
    });
    window.addEventListener('touchmove', handleScrollOrWheel, {
      capture: true,
      passive: true,
    });
    window.addEventListener('scroll', handleScrollOrWheel, {
      capture: true,
      passive: true,
    });
    window.addEventListener('keydown', handleKeyDown);
    if (enablePinning) {
      window.addEventListener('mousedown', handlePointerDown, true);
    }

    return () => {
      window.removeEventListener('wheel', handleScrollOrWheel, {
        capture: true,
      });
      window.removeEventListener('touchmove', handleScrollOrWheel, {
        capture: true,
      });
      window.removeEventListener('scroll', handleScrollOrWheel, {
        capture: true,
      });
      window.removeEventListener('keydown', handleKeyDown);
      if (enablePinning) {
        window.removeEventListener('mousedown', handlePointerDown, true);
      }
    };
  }, [open, enablePinning, handleCloseImmediately]);

  return {
    anchorEl,
    open,
    pinned,
    handleOpen,
    handleTogglePin,
    handleClose,
    cancelClose,
    handleCloseImmediately,
  };
};
