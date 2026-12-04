// Fade only the edges that have more content, as in the extension's picker.
export function scrollFade(node: HTMLElement, axis: 'x' | 'y' = 'y') {
	const horizontal = axis === 'x';
	const sync = () => {
		const offset = horizontal ? node.scrollLeft : node.scrollTop;
		const viewport = horizontal ? node.clientWidth : node.clientHeight;
		const content = horizontal ? node.scrollWidth : node.scrollHeight;
		const start = offset > 1;
		const end = offset + viewport < content - 1;
		node.style.maskImage =
			start || end
				? `linear-gradient(to ${horizontal ? 'right' : 'bottom'}, ${start ? 'transparent 0, black 18px' : 'black 0'}, ${end ? 'black calc(100% - 18px), transparent 100%' : 'black 100%'})`
				: '';
	};

	const resize = new ResizeObserver(sync);
	const mutations = new MutationObserver(sync);
	resize.observe(node);
	mutations.observe(node, { childList: true, subtree: true, characterData: true });
	node.addEventListener('scroll', sync, { passive: true });
	sync();

	return {
		destroy() {
			resize.disconnect();
			mutations.disconnect();
			node.removeEventListener('scroll', sync);
			node.style.maskImage = '';
		}
	};
}
