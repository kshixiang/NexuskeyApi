/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { api } from '@/lib/api'
import type { PricingData } from './types'

// ----------------------------------------------------------------------------
// Pricing APIs
// ----------------------------------------------------------------------------

// Get model pricing data
export async function getPricing(): Promise<PricingData> {
  const res = await api.get('/api/pricing')
  return res.data
}

export interface ChanshuiScoreHistory {
  created_at: number
  score: number
  sample_count: number
}

export interface ChanshuiModelScores {
  group: string
  model: string
  current_score: number
  history: ChanshuiScoreHistory[]
}

// Read-only audit scores for the model details page (login required).
export async function getModelAuditScores(
  group: string,
  model: string
): Promise<ChanshuiModelScores> {
  const res = await api.get('/api/chanshui/public/scores', {
    params: { group, model },
  })
  return res.data.data
}

export interface ChanshuiModelCard {
  group: string
  model: string
  latest_score: number
  best_score: number
  audit_count: number
  last_audit_at: number
}

// Aggregated quality-test cards for every audited (group, model) pair.
export async function getModelAuditCards(): Promise<ChanshuiModelCard[]> {
  const res = await api.get('/api/chanshui/public/models')
  return res.data.data
}
