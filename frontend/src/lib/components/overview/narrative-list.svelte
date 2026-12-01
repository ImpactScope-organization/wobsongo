<script lang="ts">
	import { isSpiking, type NarrativeSummary } from '#lib/domain/narrative.js';
	import { formatNumber, formatPercent } from '#lib/utils/format.js';
	import { m } from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.js';
	import HarmScore from '../common/harm-score.svelte';
	import ReviewStatusBadge from '../common/review-status-badge.svelte';
	import Sparkline from '../common/sparkline.svelte';
	import VerdictBadge from '../common/verdict-badge.svelte';

	interface Props {
		/** Already ranked, highest volume first. */
		narratives: readonly NarrativeSummary[];
		/** Accessible name for the list. */
		label?: string;
		/** Link for a narrative's detail page. */
		hrefFor?: (id: string) => string;
		emptyText?: string;
		class?: string;
	}

	let {
		narratives,
		label = m.nav_narratives(),
		hrefFor = (id) => `/narratives/${encodeURIComponent(id)}`,
		emptyText = m.overview_narratives_empty(),
		class: className
	}: Props = $props();
</script>

{#if narratives.length === 0}
	<p
		class={cn(
			'border-t border-rule px-5 py-8 text-center text-sm text-muted-foreground',
			className
		)}
	>
		{emptyText}
	</p>
{:else}
	<ol aria-label={label} class={cn(className, 'mb-4')}>
		{#each narratives as narrative, index (narrative.id)}
			{@const spiking = isSpiking(narrative.growthPct)}
			<li class="relative border-t border-rule hover:bg-muted has-focus-visible:bg-muted">
				<div class="flex flex-wrap items-center gap-x-[1.125rem] gap-y-3.5 px-5 py-3.5">
					<span class="w-[1.125rem] font-mono text-[0.8125rem] font-semibold text-faint-foreground">
						{index + 1}
					</span>

					<div class="flex min-w-0 flex-[1_1_16rem] flex-col gap-1.5">
						<!-- The title link's ::after stretches over the whole row. -->
						<a
							href={hrefFor(narrative.id)}
							class="text-[0.9375rem]/snug font-semibold text-pretty outline-none after:absolute after:inset-0 focus-visible:underline"
						>
							{narrative.title}
						</a>
						<div
							class="flex flex-wrap items-center gap-1.5 text-[0.71875rem] text-muted-foreground"
						>
							<VerdictBadge verdict={narrative.verdict} />
							<span>{narrative.domain}</span>
							<span aria-hidden="true">·</span>
							<HarmScore harm={narrative.harm} />
						</div>
					</div>

					<div class="ml-auto flex min-w-0 flex-wrap items-center justify-end gap-[1.125rem]">
						<Sparkline
							values={narrative.trend}
							tone={spiking ? 'signal' : 'muted'}
							label={spiking ? m.overview_volume_trend_spiking() : m.overview_volume_trend()}
						/>
						<div class="w-16 text-right font-mono">
							<div class="text-[0.9375rem] font-semibold">
								{formatNumber(narrative.volume)}<span class="sr-only"
									>&nbsp;{m.overview_sr_messages()}</span
								>
							</div>
							<div
								data-spiking={spiking || undefined}
								class="text-[0.71875rem] font-medium text-muted-foreground data-spiking:text-signal"
							>
								{formatPercent(narrative.growthPct, { signed: true })}<span class="sr-only"
									>&nbsp;{m.overview_sr_growth()}</span
								>
							</div>
						</div>
						<ReviewStatusBadge status={narrative.status} class="w-fit max-w-full min-w-28" />
					</div>
				</div>
			</li>
		{/each}
	</ol>
{/if}
