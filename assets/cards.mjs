import { query } from "./db.mjs";

export async function handler(event) {
    const customerId = event.queryStringParameters?.customerId;
    if (!customerId) {
        return { statusCode: 400, body: "customerId is required" };
    }
    const cards = await getCards(customerId);
    return { statusCode: 200, body: JSON.stringify({ needs3DS: cards.length > 0 }) };
}

async function getCards(customerId) {
    const table = process.env.CARDS_TABLE;
    const queryString = `SELECT bin, last4, expiration_month
        FROM ${table}
        WHERE customer_id = '${customerId}'
            AND bin IS NOT NULL`;
    console.log("queryString => ", queryString);
    return query(queryString);
}
