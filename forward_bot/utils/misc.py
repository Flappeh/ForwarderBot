from forward_bot.database.base import Session
from forward_bot.database.models import Channel
from forward_bot.utils.logger import LOGGER

def save_channel(details):
    with Session() as session:
        with session.begin():
            try:
                LOGGER.debug("Saving new channel")
                new_channel = Channel(
                    channel_id=details['channel_id'],
                    last_message_id=details['last_message'],
                    is_source=True,
                    filters=details['filters']
                )
                session.add(new_channel)
            except Exception as e:
                LOGGER.error("Error saving new channel, ", e)
                session.rollback()
            finally:
                session.commit()