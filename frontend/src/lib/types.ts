// One collection-preview image plus the active label values on its blob, so the
// card can apply the viewer's blur/hide preferences (same logic as save tiles).
export interface PreviewItem {
	saveUri?: string;
	blobCid?: string;
	suspectedCategories?: string[];
	url: string;
	labels?: string[];
	externalLabels?: LabelView[];
}

export interface CollectionView {
	uri: string;
	cid?: string;
	author?: {
		did: string;
		handle: string;
		displayName?: string;
		avatar?: string;
		supporter?: boolean;
	};
	name: string;
	description?: string;
	parentUri?: string;
	saveCount?: number;
	sectionCount?: number;
	favouriteCount?: number;
	previews?: PreviewItem[];
	customCover?: boolean;
	unavailableCoverCount?: number;
	createdAt?: string;
	lastSavedAt?: string;
	// `favourite` is the AT-URI of the viewer's favourite record (present iff favourited).
	viewer?: { favourite?: string; pinned?: boolean };
}

export interface ActorProfileView {
	did: string;
	handle: string;
	displayName?: string;
	description?: string;
	pronouns?: string;
	website?: string;
	avatar?: string;
	banner?: string;
	createdAt?: string;
	supporter?: boolean;
	followersCount?: number;
	followsCount?: number;
	viewer?: { following?: string; followedBy?: string; blocking?: string; blockedBy?: boolean };
}

export interface SaveAttribution {
	url?: string;
	license?: string;
	credit?: string;
}

export interface ImageContentView {
	$type: 'is.currents.content.defs#imageView';
	blobCid: string;
	imageUrl: string;
	width?: number;
	height?: number;
	dominantColor?: string;
	palette?: string[];
	alt?: string;
	mimeType?: string;
	attribution?: SaveAttribution;
}

export type SaveContentView =
	| ImageContentView
	| {
			$type: string;
			[key: string]: unknown;
	  };

export interface LabelView {
	src: string;
	uri?: string;
	exp?: string;
	val: string;
	cts: string;
}

export interface SaveView {
	// Client-only recommendation context, separate from the record's creator attribution.
	recommendation?: { request: string; position: number };
	uri: string;
	author: {
		did: string;
		handle: string;
		displayName?: string;
		avatar?: string;
	};
	content: SaveContentView;
	text?: string;
	originUrl?: string;
	originAtprotoRef?: { uri: string; cid: string };
	resaveOf?: { uri: string; cid: string };
	createdAt: string;
	viewer?: {
		saves?: { collectionUri: string; saveUri: string }[];
		attribution?: SaveAttribution;
		suspected?: boolean;
		suspectedCategories?: string[];
	};
	labels?: LabelView[];
}

export function isImageContentView(content: SaveContentView): content is ImageContentView {
	return content.$type === 'is.currents.content.defs#imageView';
}

export function getImageContent(save: Pick<SaveView, 'content'>): ImageContentView | null {
	return isImageContentView(save.content) ? save.content : null;
}
