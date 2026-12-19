import { h5ApiPath, http } from '@/utils/http'

export interface H5Genre {
  key: string
  label: string
}

export interface H5LotterySlot {
  letter: string
  no: number
}

export interface H5LotteryEntry {
  name: string
  genre: string
  genreLabel: string
  ageGroup: string
  program: string
  institution: string
  slot?: H5LotterySlot | null
  drawnAt?: string | null
  autoDrawn: boolean
  drawn: boolean
}

export interface H5LotteryMeta {
  eventName: string
  genres: H5Genre[]
  startAt?: string | null
  endAt?: string | null
  serverTime?: string
  status: 'not_started' | 'ongoing' | 'ended' | string
  disabled: boolean
  competitionTime: string
  competitionVenue: string
  authorized: boolean
}

export interface H5LotteryChoice {
  key: string
  label: string
}

export interface H5LotteryDrawResponse {
  status: 'drawn' | 'already_drawn' | 'choose_genre' | string
  entries: H5LotteryEntry[]
  choices: H5LotteryChoice[]
}

export interface H5AudioReviewEntry {
  playerName: string
  programName: string
  audioUrl: string
  updatedAt?: string | null
  originalFilename: string
}

export interface H5AudioReviewResponse {
  eventName: string
  entries: H5AudioReviewEntry[]
}

export const lotteryApi = {
  getMeta(token: string) {
    return http.get<H5LotteryMeta>(`/h5/lottery/${encodeURIComponent(token)}`)
  },
  lookup(token: string, idCard: string, name?: string) {
    return http.post<{ entries: H5LotteryEntry[] }>(`/h5/lottery/${encodeURIComponent(token)}/lookup`, {
      id_card: idCard,
      name: name || '',
    })
  },
  query(token: string, idCard: string) {
    return http.post<{ entries: H5LotteryEntry[] }>(`/h5/lottery/${encodeURIComponent(token)}/query`, {
      id_card: idCard,
    })
  },
  draw(token: string, payload: { name: string, id_card: string, genre?: string }) {
    return http.post<H5LotteryDrawResponse>(`/h5/lottery/${encodeURIComponent(token)}/draw`, {
      name: payload.name,
      id_card: payload.id_card,
      genre: payload.genre || '',
    })
  },
}

export function lotteryAuthStartUrl(token: string): string {
  return h5ApiPath(`/h5/lottery/${encodeURIComponent(token)}/auth/start`)
}

export const audioReviewApi = {
  list(token: string, keyword = '') {
    const query = keyword ? `?keyword=${encodeURIComponent(keyword)}` : ''
    return http.get<H5AudioReviewResponse>(`/h5/audio-review/${encodeURIComponent(token)}${query}`)
  },
}
