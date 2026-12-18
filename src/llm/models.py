from dataclasses import dataclass


@dataclass(slots=True)
class WordResponse:
    answer: str
    should_search_image: bool
